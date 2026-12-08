package encrypted

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"

	"github.com/duxweb/oro"
)

const (
	extensionName = "encrypted"
	wirePrefix    = "oroenc:v1:"
	aes256KeySize = 32
)

var (
	// ErrInvalidKey is returned when a key ID is invalid or key length is not 32 bytes.
	ErrInvalidKey = errors.New("encrypted: invalid AES-256 key or key ID")
	// ErrUnknownKeyID is returned when ciphertext references an unregistered key ID.
	ErrUnknownKeyID = errors.New("encrypted: unknown key ID")
	// ErrMalformedCiphertext is returned when an encrypted payload cannot be parsed.
	ErrMalformedCiphertext = errors.New("encrypted: malformed ciphertext")
	// ErrDecryptionFailed is returned when AES-256-GCM authentication or decryption fails.
	ErrDecryptionFailed = errors.New("encrypted: decryption failed")
	// ErrUnsupportedFieldType is returned when a configured encrypted field uses an unsupported Go type.
	ErrUnsupportedFieldType = errors.New("encrypted: unsupported field type")
)

var (
	oroNullStringType = reflect.TypeOf(oro.Null[string]{})
	sqlNullStringType = reflect.TypeOf(sql.NullString{})
)

// KeyRing manages the primary AES-256-GCM encryption key and optional legacy
// decryption keys for zero-downtime key rotation.
type KeyRing struct {
	mu        sync.RWMutex
	primaryID string
	primary   cipher.AEAD
	keys      map[string]cipher.AEAD
}

// NewKeyRing constructs a KeyRing with a primary 32-byte AES-256 key.
func NewKeyRing(primaryID string, primaryKey []byte) (*KeyRing, error) {
	aead, err := newAES256GCM(primaryID, primaryKey)
	if err != nil {
		return nil, err
	}
	return &KeyRing{
		primaryID: primaryID,
		primary:   aead,
		keys: map[string]cipher.AEAD{
			primaryID: aead,
		},
	}, nil
}

// AddLegacyKey registers an additional 32-byte AES-256 key used for decrypting
// existing ciphertexts written under an older key ID.
func (r *KeyRing) AddLegacyKey(id string, key []byte) error {
	if r == nil {
		return ErrInvalidKey
	}
	aead, err := newAES256GCM(id, key)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keys == nil {
		r.keys = map[string]cipher.AEAD{}
	}
	r.keys[id] = aead
	return nil
}

// IsEncrypted reports whether value carries the oroenc:v1 wire format prefix.
func IsEncrypted(value string) bool {
	if !strings.HasPrefix(value, wirePrefix) {
		return false
	}
	rest := value[len(wirePrefix):]
	kid, payload, ok := strings.Cut(rest, ":")
	return ok && kid != "" && payload != ""
}

// Encrypt encrypts plaintext using the primary AES-256-GCM key with no AAD and
// returns oroenc:v1:<kid>:<base64url(nonce||ciphertext)>.
func (r *KeyRing) Encrypt(plaintext string) (string, error) {
	return r.EncryptWithAAD(plaintext, nil)
}

// EncryptWithAAD encrypts plaintext using the primary AES-256-GCM key bound to
// optional additional authenticated data (AAD). Empty strings are returned
// unchanged. Values that already authenticate and decrypt cleanly with a known
// key in this KeyRing and the same AAD are returned unchanged (idempotent).
// Unauthenticated strings that merely start with "oroenc:v1:" are encrypted as
// normal plaintext so callers cannot spoof the wire prefix to bypass encryption.
func (r *KeyRing) EncryptWithAAD(plaintext string, aad []byte) (string, error) {
	if plaintext == "" {
		return plaintext, nil
	}
	if r == nil {
		return "", ErrInvalidKey
	}
	if strings.HasPrefix(plaintext, wirePrefix) {
		if _, err := r.DecryptWithAAD(plaintext, aad); err == nil {
			return plaintext, nil
		}
	}
	r.mu.RLock()
	kid := r.primaryID
	aead := r.primary
	r.mu.RUnlock()
	if aead == nil || kid == "" {
		return "", ErrInvalidKey
	}

	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("encrypted: generate nonce: %w", err)
	}
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), aad)
	return wirePrefix + kid + ":" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt decrypts an oroenc:v1 value with no AAD using the matching key ID
// from the KeyRing. Empty strings and unprefixed plaintext values pass through
// unchanged.
func (r *KeyRing) Decrypt(value string) (string, error) {
	return r.DecryptWithAAD(value, nil)
}

// DecryptWithAAD decrypts an oroenc:v1 value bound to optional AAD using the
// matching key ID from the KeyRing. Empty strings and unprefixed plaintext
// values pass through unchanged.
func (r *KeyRing) DecryptWithAAD(value string, aad []byte) (string, error) {
	if value == "" || !strings.HasPrefix(value, wirePrefix) {
		return value, nil
	}
	if r == nil {
		return "", ErrInvalidKey
	}
	rest := value[len(wirePrefix):]
	kid, payload, ok := strings.Cut(rest, ":")
	if !ok || kid == "" || payload == "" {
		return "", ErrMalformedCiphertext
	}

	r.mu.RLock()
	aead, exists := r.keys[kid]
	r.mu.RUnlock()
	if !exists || aead == nil {
		return "", fmt.Errorf("%w: %s", ErrUnknownKeyID, kid)
	}

	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMalformedCiphertext, err)
	}
	nonceSize := aead.NonceSize()
	if len(raw) < nonceSize {
		return "", ErrMalformedCiphertext
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plain, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrDecryptionFailed, err)
	}
	return string(plain), nil
}

func newAES256GCM(id string, key []byte) (cipher.AEAD, error) {
	if id == "" || strings.Contains(id, ":") || len(key) != aes256KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	return aead, nil
}

// Config configures the transparent field encryption extension.
type Config struct {
	Fields []string
}

// Option configures the encrypted extension.
type Option interface {
	applyEncryptedOption(*Config)
}

type optionFunc func(*Config)

func (fn optionFunc) applyEncryptedOption(config *Config) {
	fn(config)
}

// Fields registers Go field names or database column names to be transparently
// encrypted on write and decrypted on read.
func Fields(names ...string) Option {
	return optionFunc(func(config *Config) {
		for _, name := range names {
			if name != "" {
				config.Fields = append(config.Fields, name)
			}
		}
	})
}

type extension struct {
	ring   *KeyRing
	config Config
	fields map[string]struct{}
}

// Extension returns an oro.Extension that transparently encrypts configured
// fields on write (Create, CreateMany, Update, Upsert, and TableQuery writes)
// and decrypts them on read (Find, First, Get, Stream, Chunk, Preload) as well
// as after Create and Upsert, bound to table:column AAD.
func Extension(ring *KeyRing, opts ...Option) oro.Extension {
	config := Config{}
	for _, opt := range opts {
		if opt != nil {
			opt.applyEncryptedOption(&config)
		}
	}
	fieldSet := make(map[string]struct{}, len(config.Fields))
	for _, name := range config.Fields {
		fieldSet[name] = struct{}{}
	}
	return extension{
		ring:   ring,
		config: config,
		fields: fieldSet,
	}
}

func (e extension) Name() string {
	return extensionName
}

func (e extension) Install(_ *oro.DB) error {
	if e.ring == nil {
		return ErrInvalidKey
	}
	return nil
}

// TransformsWriteValues signals Oro's batch-create fast path to route rows
// for handled models through ApplyWrite so configured fields are encrypted.
func (e extension) TransformsWriteValues() bool {
	return len(e.fields) > 0
}

// HandlesModel reports whether schema contains any configured encrypted field.
func (e extension) HandlesModel(schema *oro.ModelSchema) bool {
	if schema == nil || len(e.fields) == 0 {
		return false
	}
	for _, field := range schema.Fields {
		if e.matchesField(field) {
			return true
		}
	}
	return false
}

func (e extension) ApplyWrite(_ context.Context, db *oro.DB, spec *oro.WriteSpec) error {
	if spec == nil || len(spec.Values) == 0 || len(e.fields) == 0 {
		return nil
	}
	switch spec.Operation {
	case "create", "update", "upsert":
	default:
		return nil
	}

	schema := spec.Model
	if schema == nil && db != nil && spec.Table != "" {
		schema = oro.SchemaForTable(db, spec.Table)
	}
	tableName := spec.Table
	if schema != nil && schema.Table != "" {
		tableName = schema.Table
	}

	targetCols := e.resolveTargetColumns(schema)
	if len(targetCols) == 0 {
		return nil
	}

	for rowIndex := range spec.Values {
		row := spec.Values[rowIndex]
		if len(row) == 0 {
			continue
		}
		for key, colName := range targetCols {
			raw, exists := row[key]
			if !exists || raw == nil {
				continue
			}
			encryptedVal, err := e.encryptAny(raw, columnAAD(tableName, colName))
			if err != nil {
				return err
			}
			row[key] = encryptedVal
		}
	}
	return nil
}

// AfterModelLoad decrypts configured fields on model after mapping from DB rows
// (before model AfterFind / AfterCreate hooks and even when SkipEvents is set).
func (e extension) AfterModelLoad(_ context.Context, _ *oro.DB, schema *oro.ModelSchema, model any) error {
	if model == nil || schema == nil || len(e.fields) == 0 {
		return nil
	}
	rv := reflect.ValueOf(model)
	if !rv.IsValid() || rv.Kind() != reflect.Ptr || rv.IsNil() {
		return nil
	}
	elem := rv.Elem()
	if elem.Kind() != reflect.Struct {
		return nil
	}

	for _, field := range schema.Fields {
		if !e.matchesField(field) {
			continue
		}
		fv := elem.FieldByIndex(field.Index)
		if !fv.IsValid() || !fv.CanSet() {
			continue
		}
		if err := e.decryptReflectField(fv, columnAAD(schema.Table, field.Column)); err != nil {
			return err
		}
	}
	return nil
}

func columnAAD(table, column string) []byte {
	if table == "" && column == "" {
		return nil
	}
	return []byte(table + ":" + column)
}

func (e extension) matchesField(field oro.FieldSchema) bool {
	if _, ok := e.fields[field.Name]; ok {
		return true
	}
	if _, ok := e.fields[field.Column]; ok {
		return true
	}
	return false
}

// resolveTargetColumns maps row map keys (DB column or Go field name) to the
// canonical DB column name used for AAD binding.
func (e extension) resolveTargetColumns(schema *oro.ModelSchema) map[string]string {
	cols := make(map[string]string, len(e.fields)*2)
	if schema == nil {
		for name := range e.fields {
			cols[name] = name
		}
		return cols
	}
	for _, field := range schema.Fields {
		if e.matchesField(field) {
			cols[field.Column] = field.Column
			cols[field.Name] = field.Column
		}
	}
	return cols
}

func (e extension) encryptAny(val any, aad []byte) (any, error) {
	if val == nil {
		return nil, nil
	}
	switch v := val.(type) {
	case string:
		return e.ring.EncryptWithAAD(v, aad)
	case *string:
		if v == nil {
			return nil, nil
		}
		enc, err := e.ring.EncryptWithAAD(*v, aad)
		if err != nil {
			return nil, err
		}
		return &enc, nil
	case []byte:
		if len(v) == 0 {
			return v, nil
		}
		enc, err := e.ring.EncryptWithAAD(string(v), aad)
		if err != nil {
			return nil, err
		}
		return []byte(enc), nil
	case sql.NullString:
		if !v.Valid {
			return v, nil
		}
		enc, err := e.ring.EncryptWithAAD(v.String, aad)
		if err != nil {
			return nil, err
		}
		return sql.NullString{String: enc, Valid: true}, nil
	case *sql.NullString:
		if v == nil {
			return nil, nil
		}
		if !v.Valid {
			cp := *v
			return &cp, nil
		}
		enc, err := e.ring.EncryptWithAAD(v.String, aad)
		if err != nil {
			return nil, err
		}
		out := sql.NullString{String: enc, Valid: true}
		return &out, nil
	case oro.Null[string]:
		if !v.Valid {
			return v, nil
		}
		enc, err := e.ring.EncryptWithAAD(v.Value, aad)
		if err != nil {
			return nil, err
		}
		return oro.NullOf(enc), nil
	case *oro.Null[string]:
		if v == nil {
			return nil, nil
		}
		if !v.Valid {
			cp := *v
			return &cp, nil
		}
		enc, err := e.ring.EncryptWithAAD(v.Value, aad)
		if err != nil {
			return nil, err
		}
		out := oro.NullOf(enc)
		return &out, nil
	}

	rv := reflect.ValueOf(val)
	switch rv.Kind() {
	case reflect.String:
		enc, err := e.ring.EncryptWithAAD(rv.String(), aad)
		if err != nil {
			return nil, err
		}
		out := reflect.New(rv.Type()).Elem()
		out.SetString(enc)
		return out.Interface(), nil
	case reflect.Ptr:
		if rv.IsNil() {
			return nil, nil
		}
		if rv.Type().Elem().Kind() == reflect.String {
			enc, err := e.ring.EncryptWithAAD(rv.Elem().String(), aad)
			if err != nil {
				return nil, err
			}
			out := reflect.New(rv.Type().Elem())
			out.Elem().SetString(enc)
			return out.Interface(), nil
		}
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			if rv.Len() == 0 {
				return val, nil
			}
			enc, err := e.ring.EncryptWithAAD(string(rv.Bytes()), aad)
			if err != nil {
				return nil, err
			}
			out := reflect.MakeSlice(rv.Type(), len(enc), len(enc))
			reflect.Copy(out, reflect.ValueOf([]byte(enc)))
			return out.Interface(), nil
		}
	}
	return nil, fmt.Errorf("%w: %T", ErrUnsupportedFieldType, val)
}

func (e extension) decryptReflectField(fv reflect.Value, aad []byte) error {
	switch fv.Kind() {
	case reflect.String:
		dec, err := e.ring.DecryptWithAAD(fv.String(), aad)
		if err != nil {
			return err
		}
		fv.SetString(dec)
		return nil
	case reflect.Slice:
		if fv.Type().Elem().Kind() == reflect.Uint8 {
			if fv.Len() == 0 {
				return nil
			}
			dec, err := e.ring.DecryptWithAAD(string(fv.Bytes()), aad)
			if err != nil {
				return err
			}
			out := reflect.MakeSlice(fv.Type(), len(dec), len(dec))
			reflect.Copy(out, reflect.ValueOf([]byte(dec)))
			fv.Set(out)
			return nil
		}
		return fmt.Errorf("%w: %s", ErrUnsupportedFieldType, fv.Type())
	case reflect.Ptr:
		if fv.IsNil() {
			return nil
		}
		elemType := fv.Type().Elem()
		switch {
		case elemType.Kind() == reflect.String:
			dec, err := e.ring.DecryptWithAAD(fv.Elem().String(), aad)
			if err != nil {
				return err
			}
			out := reflect.New(elemType)
			out.Elem().SetString(dec)
			fv.Set(out)
			return nil
		case elemType == oroNullStringType:
			nullVal := fv.Elem().Interface().(oro.Null[string])
			if !nullVal.Valid {
				return nil
			}
			dec, err := e.ring.DecryptWithAAD(nullVal.Value, aad)
			if err != nil {
				return err
			}
			out := oro.NullOf(dec)
			fv.Set(reflect.ValueOf(&out))
			return nil
		case elemType == sqlNullStringType:
			nullVal := fv.Elem().Interface().(sql.NullString)
			if !nullVal.Valid {
				return nil
			}
			dec, err := e.ring.DecryptWithAAD(nullVal.String, aad)
			if err != nil {
				return err
			}
			out := sql.NullString{String: dec, Valid: true}
			fv.Set(reflect.ValueOf(&out))
			return nil
		default:
			return fmt.Errorf("%w: %s", ErrUnsupportedFieldType, fv.Type())
		}
	case reflect.Struct:
		switch fv.Type() {
		case oroNullStringType:
			nullVal := fv.Interface().(oro.Null[string])
			if !nullVal.Valid {
				return nil
			}
			dec, err := e.ring.DecryptWithAAD(nullVal.Value, aad)
			if err != nil {
				return err
			}
			fv.Set(reflect.ValueOf(oro.NullOf(dec)))
			return nil
		case sqlNullStringType:
			nullVal := fv.Interface().(sql.NullString)
			if !nullVal.Valid {
				return nil
			}
			dec, err := e.ring.DecryptWithAAD(nullVal.String, aad)
			if err != nil {
				return err
			}
			fv.Set(reflect.ValueOf(sql.NullString{String: dec, Valid: true}))
			return nil
		default:
			return fmt.Errorf("%w: %s", ErrUnsupportedFieldType, fv.Type())
		}
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedFieldType, fv.Type())
	}
}
