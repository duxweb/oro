package encrypted

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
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

// IsEncrypted reports whether value already carries a valid oroenc:v1 wire
// format prefix.
func IsEncrypted(value string) bool {
	if !strings.HasPrefix(value, wirePrefix) {
		return false
	}
	rest := value[len(wirePrefix):]
	kid, payload, ok := strings.Cut(rest, ":")
	return ok && kid != "" && payload != ""
}

// Encrypt encrypts plaintext using the primary AES-256-GCM key and returns
// oroenc:v1:<kid>:<base64url(nonce||ciphertext)>. Empty strings and values that
// already carry a valid encrypted wire prefix are returned unchanged.
func (r *KeyRing) Encrypt(plaintext string) (string, error) {
	if plaintext == "" || IsEncrypted(plaintext) {
		return plaintext, nil
	}
	if r == nil {
		return "", ErrInvalidKey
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
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return wirePrefix + kid + ":" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt decrypts an oroenc:v1 value using the matching key ID from the
// KeyRing. Empty strings and unprefixed plaintext values pass through unchanged.
func (r *KeyRing) Decrypt(value string) (string, error) {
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
	plain, err := aead.Open(nil, nonce, ciphertext, nil)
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
// fields on write (Create, CreateMany, Update, Upsert) and decrypts them on
// read (Find, First, Get, Preload) and after Create.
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
// through ApplyWrite so each row's configured fields are encrypted.
func (e extension) TransformsWriteValues() bool {
	return len(e.fields) > 0
}

func (e extension) ApplyWrite(_ context.Context, _ *oro.DB, spec *oro.WriteSpec) error {
	if spec == nil || len(spec.Values) == 0 || len(e.fields) == 0 {
		return nil
	}
	switch spec.Operation {
	case "create", "update", "upsert":
	default:
		return nil
	}

	targetKeys := e.resolveTargetKeys(spec.Model)
	if len(targetKeys) == 0 {
		return nil
	}

	for rowIndex := range spec.Values {
		row := spec.Values[rowIndex]
		if len(row) == 0 {
			continue
		}
		for key := range targetKeys {
			raw, exists := row[key]
			if !exists || raw == nil {
				continue
			}
			encryptedVal, err := e.encryptAny(raw)
			if err != nil {
				return err
			}
			row[key] = encryptedVal
		}
	}
	return nil
}

func (e extension) Events() map[oro.EventName]oro.EventHandler {
	return map[oro.EventName]oro.EventHandler{
		oro.AfterFind:   e.handleDecryptEvent,
		oro.AfterCreate: e.handleDecryptEvent,
	}
}

func (e extension) handleDecryptEvent(_ context.Context, event *oro.Event) error {
	if event == nil || event.Model == nil || event.Schema == nil || len(e.fields) == 0 {
		return nil
	}
	rv := reflect.ValueOf(event.Model)
	if !rv.IsValid() || rv.Kind() != reflect.Ptr || rv.IsNil() {
		return nil
	}
	elem := rv.Elem()
	if elem.Kind() != reflect.Struct {
		return nil
	}

	for _, field := range event.Schema.Fields {
		if !e.matchesField(field) {
			continue
		}
		fv := elem.FieldByIndex(field.Index)
		if !fv.IsValid() || !fv.CanSet() {
			continue
		}
		if err := e.decryptReflectField(fv); err != nil {
			return err
		}
	}
	return nil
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

func (e extension) resolveTargetKeys(schema *oro.ModelSchema) map[string]struct{} {
	keys := make(map[string]struct{}, len(e.fields)*2)
	if schema == nil {
		for name := range e.fields {
			keys[name] = struct{}{}
		}
		return keys
	}
	for _, field := range schema.Fields {
		if e.matchesField(field) {
			keys[field.Column] = struct{}{}
			keys[field.Name] = struct{}{}
		}
	}
	return keys
}

func (e extension) encryptAny(val any) (any, error) {
	switch v := val.(type) {
	case string:
		return e.ring.Encrypt(v)
	case *string:
		if v == nil {
			return nil, nil
		}
		enc, err := e.ring.Encrypt(*v)
		if err != nil {
			return nil, err
		}
		return &enc, nil
	case oro.Null[string]:
		if !v.Valid {
			return v, nil
		}
		enc, err := e.ring.Encrypt(v.Value)
		if err != nil {
			return nil, err
		}
		return oro.NullOf(enc), nil
	default:
		return val, nil
	}
}

func (e extension) decryptReflectField(fv reflect.Value) error {
	switch fv.Kind() {
	case reflect.String:
		dec, err := e.ring.Decrypt(fv.String())
		if err != nil {
			return err
		}
		fv.SetString(dec)
		return nil
	case reflect.Ptr:
		if fv.IsNil() || fv.Type().Elem().Kind() != reflect.String {
			return nil
		}
		dec, err := e.ring.Decrypt(fv.Elem().String())
		if err != nil {
			return err
		}
		out := reflect.New(fv.Type().Elem())
		out.Elem().SetString(dec)
		fv.Set(out)
		return nil
	case reflect.Struct:
		if fv.Type() == reflect.TypeOf(oro.Null[string]{}) {
			nullVal := fv.Interface().(oro.Null[string])
			if !nullVal.Valid {
				return nil
			}
			dec, err := e.ring.Decrypt(nullVal.Value)
			if err != nil {
				return err
			}
			fv.Set(reflect.ValueOf(oro.NullOf(dec)))
		}
		return nil
	default:
		return nil
	}
}
