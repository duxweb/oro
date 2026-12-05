package oro

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"
)

var (
	baseModelType        = reflect.TypeFor[Model]()
	definerInterfaceType = reflect.TypeFor[Definer]()
	serializeSchemaCache sync.Map // map[reflect.Type]*cachedParsedSchema
	serializeStructCache sync.Map // map[reflect.Type]*cachedStructMeta
)

type cachedParsedSchema struct {
	schema *ModelSchema
	ok     bool
}

type serializeFieldKind uint8

const (
	serializeFieldRegular serializeFieldKind = iota
	serializeFieldBaseModel
	serializeFieldEmbedded
)

type serializeFieldMeta struct {
	kind      serializeFieldKind
	index     []int
	goName    string
	jsonName  string
	omitEmpty bool
}

type cachedStructMeta struct {
	fields []serializeFieldMeta
}

func structSerializeMeta(typ reflect.Type) *cachedStructMeta {
	if cached, ok := serializeStructCache.Load(typ); ok {
		return cached.(*cachedStructMeta)
	}
	visible := reflect.VisibleFields(typ)
	fields := make([]serializeFieldMeta, 0, len(visible))
	for _, field := range visible {
		if isBaseModelField(field.Name) {
			continue
		}
		if !field.IsExported() || field.Anonymous {
			if field.Anonymous && field.Type == baseModelType {
				fields = append(fields, serializeFieldMeta{
					kind:  serializeFieldBaseModel,
					index: field.Index,
				})
			} else if field.Anonymous && isFlattenableExtensionStruct(field.Type) {
				fields = append(fields, serializeFieldMeta{
					kind:  serializeFieldEmbedded,
					index: field.Index,
				})
			}
			continue
		}
		name, skip := jsonFieldName(field)
		if skip {
			continue
		}
		fields = append(fields, serializeFieldMeta{
			kind:      serializeFieldRegular,
			index:     field.Index,
			goName:    field.Name,
			jsonName:  name,
			omitEmpty: isOmitEmpty(field),
		})
	}
	meta := &cachedStructMeta{fields: fields}
	actual, _ := serializeStructCache.LoadOrStore(typ, meta)
	return actual.(*cachedStructMeta)
}

func Serialize(value any, opts ...SerializeOption) any {
	options := applySerializeOptions(opts)
	return reflectSerializer{}.Serialize(value, options)
}

type SerializeOption interface {
	applySerializeOption(*SerializeOptions)
}

type SerializeOptions struct {
	ShowHidden bool
}

type serializeOptionFunc func(*SerializeOptions)

func (fn serializeOptionFunc) applySerializeOption(options *SerializeOptions) {
	fn(options)
}

func ShowHidden() SerializeOption {
	return serializeOptionFunc(func(options *SerializeOptions) {
		options.ShowHidden = true
	})
}

func applySerializeOptions(options []SerializeOption) SerializeOptions {
	resolved := SerializeOptions{}
	for _, option := range options {
		if option != nil {
			option.applySerializeOption(&resolved)
		}
	}
	return resolved
}

type reflectSerializer struct {
	rt      *Runtime
	schemas map[reflect.Type]*ModelSchema
}

func (serializer reflectSerializer) Serialize(value any, opts SerializeOptions) any {
	if serializer.schemas == nil {
		serializer.schemas = map[reflect.Type]*ModelSchema{}
	}
	return serializer.serializeValue(reflect.ValueOf(value), opts, map[visitKey]struct{}{})
}

type visitKey struct {
	typ reflect.Type
	ptr uintptr
}

func (serializer reflectSerializer) serializeValue(value reflect.Value, opts SerializeOptions, seen map[visitKey]struct{}) any {
	if !value.IsValid() {
		return nil
	}
	if value.Kind() == reflect.Interface {
		if value.IsNil() {
			return nil
		}
		return serializer.serializeValue(value.Elem(), opts, seen)
	}
	var pushed []visitKey
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			for _, k := range pushed {
				delete(seen, k)
			}
			return nil
		}
		key := visitKey{typ: value.Type(), ptr: value.Pointer()}
		if _, ok := seen[key]; ok {
			for _, k := range pushed {
				delete(seen, k)
			}
			return nil
		}
		seen[key] = struct{}{}
		pushed = append(pushed, key)
		value = value.Elem()
	}
	if len(pushed) > 0 {
		defer func() {
			for _, k := range pushed {
				delete(seen, k)
			}
		}()
	}

	if value.CanInterface() {
		if raw, ok := value.Interface().(JSONRaw); ok {
			return json.RawMessage(raw)
		}
		if value.Type() == timeType {
			return value.Interface()
		}
	}

	switch value.Kind() {
	case reflect.Struct:
		return serializer.serializeStruct(value, opts, seen)
	case reflect.Slice, reflect.Array:
		items := make([]any, 0, value.Len())
		for index := 0; index < value.Len(); index++ {
			items = append(items, serializer.serializeValue(value.Index(index), opts, seen))
		}
		return items
	case reflect.Map:
		return serializer.serializeMap(value, opts, seen)
	default:
		if value.CanInterface() {
			return value.Interface()
		}
		return nil
	}
}

func (serializer reflectSerializer) serializeStruct(value reflect.Value, opts SerializeOptions, seen map[visitKey]struct{}) any {
	if value.CanInterface() {
		if raw, ok := value.Interface().(JSONRaw); ok {
			return json.RawMessage(raw)
		}
		if nullValue, ok := serializeNull(value.Interface()); ok {
			return nullValue
		}
	}
	typ := value.Type()
	schema, _ := serializer.schemaForType(typ)
	meta := structSerializeMeta(typ)
	output := make(Map, len(meta.fields)+3)
	for _, field := range meta.fields {
		switch field.kind {
		case serializeFieldBaseModel:
			if fieldValue, ok := fieldByIndexReadSafe(value, field.index); ok {
				serializer.serializeBaseModel(fieldValue, output, opts, seen)
			}
		case serializeFieldEmbedded:
			if fieldValue, ok := fieldByIndexReadSafe(value, field.index); ok {
				serializer.serializeEmbeddedFields(fieldValue, output, opts, seen)
			}
		case serializeFieldRegular:
			if schema != nil && !opts.ShowHidden {
				if fieldSchema, ok := schema.FieldByGo[field.goName]; ok && fieldSchema.Hidden {
					continue
				}
			}
			fieldValue, ok := fieldByIndexReadSafe(value, field.index)
			if !ok {
				continue
			}
			if field.omitEmpty && fieldValue.IsZero() {
				continue
			}
			output[field.jsonName] = serializer.serializeValue(fieldValue, opts, seen)
		}
	}
	if schema != nil {
		serializer.serializeRelations(value, schema, output, opts, seen)
	}
	return output
}

func (serializer reflectSerializer) serializeBaseModel(value reflect.Value, output Map, opts SerializeOptions, seen map[visitKey]struct{}) {
	if !value.IsValid() || value.Type() != baseModelType {
		return
	}
	if value.CanInterface() {
		if m, ok := value.Interface().(Model); ok {
			output["id"] = m.ID
			output["created_at"] = m.CreatedAt
			output["updated_at"] = m.UpdatedAt
			return
		}
	}
	for _, field := range []struct {
		goName string
		json   string
	}{
		{goName: "ID", json: "id"},
		{goName: "CreatedAt", json: "created_at"},
		{goName: "UpdatedAt", json: "updated_at"},
	} {
		fieldValue := value.FieldByName(field.goName)
		if !fieldValue.IsValid() {
			continue
		}
		output[field.json] = serializer.serializeValue(fieldValue, opts, seen)
	}
}

func (serializer reflectSerializer) serializeEmbeddedFields(value reflect.Value, output Map, opts SerializeOptions, seen map[visitKey]struct{}) {
	if !value.IsValid() {
		return
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return
	}
	for _, field := range reflect.VisibleFields(value.Type()) {
		if !field.IsExported() || field.Anonymous {
			continue
		}
		name, skip := jsonFieldName(field)
		if skip {
			continue
		}
		fieldValue, ok := fieldByIndexReadSafe(value, field.Index)
		if !ok {
			continue
		}
		if isOmitEmpty(field) && fieldValue.IsZero() {
			continue
		}
		output[name] = serializer.serializeValue(fieldValue, opts, seen)
	}
}

func (serializer reflectSerializer) serializeMap(value reflect.Value, opts SerializeOptions, seen map[visitKey]struct{}) any {
	output := Map{}
	iter := value.MapRange()
	for iter.Next() {
		key := iter.Key()
		if key.Kind() != reflect.String {
			continue
		}
		output[key.String()] = serializer.serializeValue(iter.Value(), opts, seen)
	}
	return output
}

func (serializer reflectSerializer) serializeRelations(value reflect.Value, schema *ModelSchema, output Map, opts SerializeOptions, seen map[visitKey]struct{}) {
	state := serializer.modelState(value)
	if state == nil || state.relations == nil {
		return
	}
	relations := map[string]RelationSchema{}
	for _, relation := range schema.Relations {
		relations[relation.Name] = relation
	}
	for name, loaded := range state.relations {
		if !loaded.loaded {
			continue
		}
		relation, ok := relations[name]
		if !ok {
			relation = RelationSchema{Name: name}
		}
		jsonName := relation.JSONName
		if jsonName == "" {
			jsonName = Snake(name)
		}
		if loaded.one != nil {
			output[jsonName] = serializer.serializeValue(reflect.ValueOf(loaded.one), opts, seen)
			continue
		}
		if relation.Kind == RelationHasOne || relation.Kind == RelationBelongsTo || relation.Kind == RelationDynamicBelongsTo {
			output[jsonName] = nil
			continue
		}
		if loaded.many != nil {
			items := make([]any, 0, len(loaded.many))
			for _, item := range loaded.many {
				items = append(items, serializer.serializeValue(reflect.ValueOf(item), opts, seen))
			}
			output[jsonName] = items
		} else {
			output[jsonName] = nil
		}
	}
}

func (serializer reflectSerializer) modelState(value reflect.Value) *modelState {
	modelField := value.FieldByName("Model")
	if !modelField.IsValid() || !modelField.CanAddr() || modelField.Type() != baseModelType {
		return nil
	}
	return modelField.Addr().Interface().(*Model).relationState()
}

func (serializer reflectSerializer) schemaForType(typ reflect.Type) (*ModelSchema, bool) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if serializer.schemas != nil {
		if schema, ok := serializer.schemas[typ]; ok {
			return schema, schema != nil
		}
	}
	if serializer.rt != nil && serializer.rt.Registry != nil {
		if schema, ok := serializer.rt.Registry.GetType(typ); ok {
			if serializer.schemas != nil {
				serializer.schemas[typ] = schema
			}
			return schema, true
		}
	}
	if cached, ok := serializeSchemaCache.Load(typ); ok {
		entry := cached.(*cachedParsedSchema)
		if serializer.schemas != nil {
			serializer.schemas[typ] = entry.schema
		}
		return entry.schema, entry.ok
	}
	if reflect.PointerTo(typ).Implements(definerInterfaceType) || typ.Implements(definerInterfaceType) {
		schema, err := schemaParser{}.Parse(reflect.New(typ).Interface())
		if err == nil {
			serializeSchemaCache.Store(typ, &cachedParsedSchema{schema: schema, ok: true})
			if serializer.schemas != nil {
				serializer.schemas[typ] = schema
			}
			return schema, true
		}
	}
	serializeSchemaCache.Store(typ, &cachedParsedSchema{schema: nil, ok: false})
	if serializer.schemas != nil {
		serializer.schemas[typ] = nil
	}
	return nil, false
}

func jsonFieldName(field reflect.StructField) (string, bool) {
	tag := field.Tag.Get("json")
	if tag == "-" {
		return "", true
	}
	if tag != "" {
		name := strings.Split(tag, ",")[0]
		if name != "" {
			return name, false
		}
	}
	return field.Name, false
}

func isOmitEmpty(field reflect.StructField) bool {
	tag := field.Tag.Get("json")
	if tag == "" {
		return false
	}
	for _, part := range strings.Split(tag, ",")[1:] {
		if part == "omitempty" {
			return true
		}
	}
	return false
}

func serializeNull(value any) (any, bool) {
	reflectValue := reflect.ValueOf(value)
	reflectType := reflectValue.Type()
	if !isNullStruct(reflectType) {
		return nil, false
	}
	valid := reflectValue.FieldByName("Valid")
	if !valid.Bool() {
		return nil, true
	}
	return reflectValue.FieldByName("Value").Interface(), true
}
