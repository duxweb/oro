package registry

import (
	"reflect"
	"sync"
)

type qualifiedKey struct {
	pkgPath string
	name    string
}

type Registry[S any] struct {
	mu             sync.RWMutex
	models         map[reflect.Type]*S
	qualified      map[qualifiedKey]*S
	qualifiedIDs   map[string]*S
	identifiers    map[string]*S
	identTypes     map[string]reflect.Type
	ambiguousIDs   map[string]bool
	shortNames     map[string]*S
	shortTypes     map[string]reflect.Type
	ambiguousShort map[string]bool
}

func New[S any]() *Registry[S] {
	return &Registry[S]{
		models:         map[reflect.Type]*S{},
		qualified:      map[qualifiedKey]*S{},
		qualifiedIDs:   map[string]*S{},
		identifiers:    map[string]*S{},
		identTypes:     map[string]reflect.Type{},
		ambiguousIDs:   map[string]bool{},
		shortNames:     map[string]*S{},
		shortTypes:     map[string]reflect.Type{},
		ambiguousShort: map[string]bool{},
	}
}

func (registry *Registry[S]) Register(schema *S, model any) {
	typ := ModelType(model)
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.models[typ] = schema

	qKey := qualifiedKey{pkgPath: typ.PkgPath(), name: typ.Name()}
	registry.qualified[qKey] = schema
	if qID := QualifiedIdentifier(typ); qID != "" {
		registry.qualifiedIDs[qID] = schema
	}

	if id := ModelIdentifier(typ); id != "" {
		if existingType, ok := registry.identTypes[id]; !ok {
			registry.identifiers[id] = schema
			registry.identTypes[id] = typ
		} else if existingType == typ {
			registry.identifiers[id] = schema
		} else {
			registry.ambiguousIDs[id] = true
		}
	}

	if short := typ.Name(); short != "" {
		if existingType, ok := registry.shortTypes[short]; !ok {
			registry.shortNames[short] = schema
			registry.shortTypes[short] = typ
		} else if existingType == typ {
			registry.shortNames[short] = schema
		} else {
			registry.ambiguousShort[short] = true
		}
	}
}

func (registry *Registry[S]) Get(model any) (*S, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	schema, ok := registry.models[ModelType(model)]
	return schema, ok
}

func (registry *Registry[S]) GetType(typ reflect.Type) (*S, bool) {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	schema, ok := registry.models[typ]
	return schema, ok
}

func (registry *Registry[S]) GetQualified(pkgPath string, name string) (*S, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	schema, ok := registry.qualified[qualifiedKey{pkgPath: pkgPath, name: name}]
	return schema, ok
}

func (registry *Registry[S]) GetIdentifier(identifier string) (*S, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	if schema, ok := registry.qualifiedIDs[identifier]; ok {
		return schema, true
	}
	if !registry.ambiguousIDs[identifier] {
		if schema, ok := registry.identifiers[identifier]; ok {
			return schema, true
		}
	}
	if !registry.ambiguousShort[identifier] {
		if schema, ok := registry.shortNames[identifier]; ok {
			return schema, true
		}
	}
	return nil, false
}

func (registry *Registry[S]) TypeFor(match func(*S) bool) (reflect.Type, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	for typ, schema := range registry.models {
		if match(schema) {
			return typ, true
		}
	}
	return nil, false
}

func (registry *Registry[S]) Schemas() []*S {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	schemas := make([]*S, 0, len(registry.models))
	for _, schema := range registry.models {
		schemas = append(schemas, schema)
	}
	return schemas
}

func ModelType(model any) reflect.Type {
	typ := reflect.TypeOf(model)
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ
}

func ModelIdentifier(typ reflect.Type) string {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ.String()
}

func QualifiedIdentifier(typ reflect.Type) string {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.PkgPath() == "" {
		return typ.Name()
	}
	return typ.PkgPath() + "." + typ.Name()
}
