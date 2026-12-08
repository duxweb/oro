package encrypted_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/encrypted"
	_ "modernc.org/sqlite"
)

type secretOwner struct {
	oro.Model
	Name string
}

func (secretOwner) Define(s *oro.SchemaBuilder) {
	s.Table("secret_owners")
	s.Field("Name").String()
}

func (owner secretOwner) Credentials() oro.Relation {
	return oro.HasMany(owner, "Credentials", "secretCredential").
		ForeignKey("OwnerID").
		ReferenceKey("ID")
}

type secretCredential struct {
	oro.Model
	OwnerID uint64
	Label   string
	Secret  string
	Notes   oro.Null[string]
}

func (secretCredential) Define(s *oro.SchemaBuilder) {
	s.Table("secret_credentials")
	s.Field("OwnerID").Column("owner_id").UnsignedBigInt()
	s.Field("Label").String()
	s.Field("Secret").String()
	s.Field("Notes").String().Nullable()
}

func makeKey(b byte) []byte {
	return bytes.Repeat([]byte{b}, 32)
}

func openEncryptedDB(t *testing.T, ring *encrypted.KeyRing) (*oro.DB, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
		Extensions: []oro.Extension{
			encrypted.Extension(ring, encrypted.Fields("Secret", "Notes")),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(secretOwner{}, secretCredential{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	return db, ctx
}

func TestEncryptedCreateReadUpdatePreloadAndRawSQL(t *testing.T) {
	ring, err := encrypted.NewKeyRing("k1", makeKey(0x11))
	if err != nil {
		t.Fatal(err)
	}
	db, ctx := openEncryptedDB(t, ring)

	owner, err := db.Use[secretOwner]().Create(ctx, &secretOwner{Name: "alice"})
	if err != nil {
		t.Fatal(err)
	}

	// Create: returned model has plaintext; raw SQL stores ciphertext
	created, err := db.Use[secretCredential]().Create(ctx, &secretCredential{
		OwnerID: owner.ID,
		Label:   "api-token",
		Secret:  "super-secret-token",
		Notes:   oro.NullOf("private-note"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Secret != "super-secret-token" || !created.Notes.Valid || created.Notes.Value != "private-note" {
		t.Fatalf("expected plaintext on created model, got %#v", created)
	}

	// Verify with raw SQL that the database stores ciphertext, not plaintext
	rawRow, err := db.Raw("select secret, notes from secret_credentials where id = ?", created.ID).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rawSecret, _ := rawRow["secret"].(string)
	rawNotes, _ := rawRow["notes"].(string)
	if !strings.HasPrefix(rawSecret, "oroenc:v1:k1:") || strings.Contains(rawSecret, "super-secret-token") {
		t.Fatalf("expected encrypted secret in DB, got %q", rawSecret)
	}
	if !strings.HasPrefix(rawNotes, "oroenc:v1:k1:") || strings.Contains(rawNotes, "private-note") {
		t.Fatalf("expected encrypted notes in DB, got %q", rawNotes)
	}

	// Find, First, Get decrypt transparently
	found, err := db.Use[secretCredential]().Find(ctx, created.ID)
	if err != nil || found == nil || found.Secret != "super-secret-token" || found.Notes.Value != "private-note" {
		t.Fatalf("Find failed to decrypt: %#v err=%v", found, err)
	}
	first, err := db.Use[secretCredential]().Where("ID", created.ID).First(ctx)
	if err != nil || first == nil || first.Secret != "super-secret-token" {
		t.Fatalf("First failed to decrypt: %#v err=%v", first, err)
	}
	all, err := db.Use[secretCredential]().Get(ctx)
	if err != nil || len(all) != 1 || all[0].Secret != "super-secret-token" {
		t.Fatalf("Get failed to decrypt: %#v err=%v", all, err)
	}

	// Preload decrypts transparently
	owners, err := db.Use[secretOwner]().With("Credentials").Get(ctx)
	if err != nil || len(owners) != 1 {
		t.Fatalf("Preload Get failed: %#v err=%v", owners, err)
	}
	creds, err := owners[0].Credentials().Many[secretCredential]()
	if err != nil || len(creds) != 1 || creds[0].Secret != "super-secret-token" || creds[0].Notes.Value != "private-note" {
		t.Fatalf("Preload failed to decrypt relation: %#v err=%v", creds, err)
	}

	// Update encrypts new plaintext
	if _, err := db.Use[secretCredential]().Where("ID", created.ID).Update(ctx, oro.Map{
		"Secret": "rotated-secret",
	}); err != nil {
		t.Fatal(err)
	}
	rawRow, err = db.Raw("select secret from secret_credentials where id = ?", created.ID).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rawSecret, _ = rawRow["secret"].(string)
	if !strings.HasPrefix(rawSecret, "oroenc:v1:k1:") || strings.Contains(rawSecret, "rotated-secret") {
		t.Fatalf("expected updated secret encrypted in DB, got %q", rawSecret)
	}
	found, err = db.Use[secretCredential]().Find(ctx, created.ID)
	if err != nil || found.Secret != "rotated-secret" {
		t.Fatalf("expected decrypted updated secret, got %#v err=%v", found, err)
	}

	// Idempotency: re-saving an already-encrypted value does not double-encrypt
	if _, err := db.Use[secretCredential]().Where("ID", created.ID).Update(ctx, oro.Map{
		"Secret": rawSecret,
	}); err != nil {
		t.Fatal(err)
	}
	found, err = db.Use[secretCredential]().Find(ctx, created.ID)
	if err != nil || found.Secret != "rotated-secret" {
		t.Fatalf("expected idempotent re-save to decrypt cleanly, got %#v err=%v", found, err)
	}

	// CreateMany + empty string pass-through
	if _, err := db.Use[secretCredential]().CreateMany(ctx, []*secretCredential{
		{OwnerID: owner.ID, Label: "batch-1", Secret: "batch-secret-1"},
		{OwnerID: owner.ID, Label: "batch-empty", Secret: ""},
	}); err != nil {
		t.Fatal(err)
	}
	rawBatch, err := db.Raw("select label, secret from secret_credentials where label in (?, ?) order by label", "batch-1", "batch-empty").Get(ctx)
	if err != nil || len(rawBatch) != 2 {
		t.Fatalf("raw batch query failed: %#v err=%v", rawBatch, err)
	}
	if !strings.HasPrefix(rawBatch[0]["secret"].(string), "oroenc:v1:k1:") {
		t.Fatalf("expected batch-1 encrypted in DB, got %q", rawBatch[0]["secret"])
	}
	if rawBatch[1]["secret"].(string) != "" {
		t.Fatalf("expected empty string pass-through in DB, got %q", rawBatch[1]["secret"])
	}
	batchItem, err := db.Use[secretCredential]().Where("Label", "batch-1").First(ctx)
	if err != nil || batchItem == nil || batchItem.Secret != "batch-secret-1" {
		t.Fatalf("expected batch-1 decrypted, got %#v err=%v", batchItem, err)
	}
}

func TestEncryptedKeyRotationAndErrors(t *testing.T) {
	ring1, err := encrypted.NewKeyRing("k1", makeKey(0x21))
	if err != nil {
		t.Fatal(err)
	}
	// Encrypt a value under k1 bound to table:column AAD
	cipherK1, err := ring1.EncryptWithAAD("legacy-payload", []byte("secret_credentials:secret"))
	if err != nil {
		t.Fatal(err)
	}

	// Rotate to k2 primary + k1 legacy
	ring2, err := encrypted.NewKeyRing("k2", makeKey(0x22))
	if err != nil {
		t.Fatal(err)
	}
	if err := ring2.AddLegacyKey("k1", makeKey(0x21)); err != nil {
		t.Fatal(err)
	}

	db, ctx := openEncryptedDB(t, ring2)

	// Insert pre-existing k1 ciphertext directly via Raw SQL
	if _, err := db.Raw(
		"insert into secret_credentials (owner_id, label, secret) values (?, ?, ?)",
		1, "legacy", cipherK1,
	).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	// Reading decrypts k1 transparently
	legacy, err := db.Use[secretCredential]().Where("Label", "legacy").First(ctx)
	if err != nil || legacy == nil || legacy.Secret != "legacy-payload" {
		t.Fatalf("expected legacy k1 decrypted via rotated ring, got %#v err=%v", legacy, err)
	}

	// Tampered ciphertext returns a clean error
	tampered := cipherK1[:len(cipherK1)-2] + "AA"
	if _, err := db.Raw(
		"insert into secret_credentials (owner_id, label, secret) values (?, ?, ?)",
		1, "tampered", tampered,
	).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[secretCredential]().Where("Label", "tampered").First(ctx); !errors.Is(err, encrypted.ErrDecryptionFailed) && !errors.Is(err, encrypted.ErrMalformedCiphertext) {
		t.Fatalf("expected decryption error on tampered ciphertext, got %v", err)
	}

	// Unknown key ID returns ErrUnknownKeyID
	unknownKID := strings.Replace(cipherK1, "oroenc:v1:k1:", "oroenc:v1:k99:", 1)
	if _, err := db.Raw(
		"insert into secret_credentials (owner_id, label, secret) values (?, ?, ?)",
		1, "unknown", unknownKID,
	).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[secretCredential]().Where("Label", "unknown").First(ctx); !errors.Is(err, encrypted.ErrUnknownKeyID) {
		t.Fatalf("expected ErrUnknownKeyID, got %v", err)
	}

	// Invalid key length rejected
	if _, err := encrypted.NewKeyRing("k1", []byte("short")); !errors.Is(err, encrypted.ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey for short key, got %v", err)
	}
}

type secretNamedString string

type hookedEncryptedModel struct {
	oro.Model
	Code           string
	Secret         secretNamedString
	Payload        []byte
	SqlNote        sql.NullString
	PtrNull        *oro.Null[string]
	HookSeenCreate string
	HookSeenFind   string
}

func (hookedEncryptedModel) Define(s *oro.SchemaBuilder) {
	s.Table("hooked_encrypted_models")
	s.Field("Code").String().Unique()
	s.Field("Secret").String()
	s.Field("Payload").Binary().Nullable()
	s.Field("SqlNote").Column("sql_note").String().Nullable()
	s.Field("PtrNull").Column("ptr_null").String().Nullable()
	s.Field("HookSeenCreate").Ignore()
	s.Field("HookSeenFind").Ignore()
}

func (m *hookedEncryptedModel) AfterCreate(_ context.Context, _ *oro.Hook) error {
	m.HookSeenCreate = string(m.Secret)
	return nil
}

func (m *hookedEncryptedModel) AfterFind(_ context.Context, _ *oro.Hook) error {
	m.HookSeenFind = string(m.Secret)
	return nil
}

type badEncryptedTypeModel struct {
	oro.Model
	Secret int
}

func (badEncryptedTypeModel) Define(s *oro.SchemaBuilder) {
	s.Table("bad_encrypted_types")
	s.Field("Secret").Int()
}

func TestEncryptedRedesignHooksUpsertSkipEventsTableQuerySpoofTypesAndAAD(t *testing.T) {
	ring, err := encrypted.NewKeyRing("k1", makeKey(0x33))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := oro.Open(oro.Config{
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: sqlite.Open(":memory:")},
		},
		Extensions: []oro.Extension{
			encrypted.Extension(ring, encrypted.Fields("Secret", "Notes", "Payload", "SqlNote", "PtrNull")),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(secretOwner{}, secretCredential{}, hookedEncryptedModel{}, badEncryptedTypeModel{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	// 1. Named string, []byte, sql.NullString, *oro.Null[string], AND AfterCreate/AfterFind see plaintext!
	ptrNull := oro.NullOf("ptr-secret")
	created, err := db.Use[hookedEncryptedModel]().Create(ctx, &hookedEncryptedModel{
		Code:    "c1",
		Secret:  "named-secret",
		Payload: []byte("bytes-secret"),
		SqlNote: sql.NullString{String: "sql-note-secret", Valid: true},
		PtrNull: &ptrNull,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.HookSeenCreate != "named-secret" {
		t.Fatalf("AfterCreate saw non-plaintext secret: %q", created.HookSeenCreate)
	}
	if string(created.Payload) != "bytes-secret" || !created.SqlNote.Valid || created.SqlNote.String != "sql-note-secret" || created.PtrNull == nil || created.PtrNull.Value != "ptr-secret" {
		t.Fatalf("created model fields not decrypted: %#v", created)
	}

	// Verify DB stores ciphertext for all types
	rawRow, err := db.Raw("select secret, payload, sql_note, ptr_null from hooked_encrypted_models where id = ?", created.ID).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := rawRow["secret"].(string); !strings.HasPrefix(s, "oroenc:v1:k1:") {
		t.Fatalf("expected encrypted named string in DB, got %q", s)
	}
	if b, ok := rawRow["payload"].([]byte); !ok || !strings.HasPrefix(string(b), "oroenc:v1:k1:") {
		t.Fatalf("expected encrypted []byte in DB, got %#v", rawRow["payload"])
	}
	if s, _ := rawRow["sql_note"].(string); !strings.HasPrefix(s, "oroenc:v1:k1:") {
		t.Fatalf("expected encrypted sql.NullString in DB, got %q", s)
	}
	if s, _ := rawRow["ptr_null"].(string); !strings.HasPrefix(s, "oroenc:v1:k1:") {
		t.Fatalf("expected encrypted *oro.Null[string] in DB, got %q", s)
	}

	// Find runs decryption BEFORE AfterFind hook AND even with SkipEvents()!
	found, err := db.Use[hookedEncryptedModel]().SkipEvents().Find(ctx, created.ID)
	if err != nil || found == nil {
		t.Fatalf("Find with SkipEvents failed: %#v err=%v", found, err)
	}
	if found.HookSeenFind != "named-secret" || found.Secret != "named-secret" || string(found.Payload) != "bytes-secret" || found.SqlNote.String != "sql-note-secret" || found.PtrNull == nil || found.PtrNull.Value != "ptr-secret" {
		t.Fatalf("Find with SkipEvents did not decrypt before AfterFind: %#v", found)
	}

	// 2. Upsert encrypts and decrypts returned model!
	upserted, err := db.Use[hookedEncryptedModel]().Upsert(ctx, &hookedEncryptedModel{
		Code:   "c1",
		Secret: "upserted-secret",
	}, oro.ConflictBy("Code").Update("Secret"))
	if err != nil {
		t.Fatal(err)
	}
	if upserted.Secret != "upserted-secret" {
		t.Fatalf("Upsert did not decrypt returned model: %q", upserted.Secret)
	}

	// 3. TableQuery write resolves schema via SchemaForTable & binds matching AAD
	if _, err := db.Table("secret_credentials").Create(ctx, oro.Map{
		"owner_id": 1,
		"label":    "via-table",
		"secret":   "table-secret",
		"notes":    "table-notes",
	}); err != nil {
		t.Fatal(err)
	}
	rawTableRow, err := db.Raw("select secret, notes from secret_credentials where label = ?", "via-table").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rawSecret, _ := rawTableRow["secret"].(string)
	rawNotes, _ := rawTableRow["notes"].(string)
	if !strings.HasPrefix(rawSecret, "oroenc:v1:k1:") || strings.Contains(rawSecret, "table-secret") {
		t.Fatalf("TableQuery did not encrypt secret: %q", rawSecret)
	}
	cred, err := db.Use[secretCredential]().Where("Label", "via-table").First(ctx)
	if err != nil || cred == nil || cred.Secret != "table-secret" || cred.Notes.Value != "table-notes" {
		t.Fatalf("ModelQuery failed to decrypt TableQuery-written row: %#v err=%v", cred, err)
	}

	// 4. AAD cross-column transplant MUST fail decryption!
	if _, err := db.Raw("update secret_credentials set secret = ? where label = ?", rawNotes, "via-table").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[secretCredential]().Where("Label", "via-table").First(ctx); !errors.Is(err, encrypted.ErrDecryptionFailed) {
		t.Fatalf("expected ErrDecryptionFailed on cross-column ciphertext transplant, got %v", err)
	}

	// 5. Spoofable "oroenc:v1:" plaintext MUST still be encrypted and round-trip cleanly!
	spoofed := "oroenc:v1:fake:not-real-ciphertext"
	spoofCred, err := db.Use[secretCredential]().Create(ctx, &secretCredential{
		OwnerID: 1,
		Label:   "spoof",
		Secret:  spoofed,
	})
	if err != nil {
		t.Fatal(err)
	}
	if spoofCred.Secret != spoofed {
		t.Fatalf("spoofed plaintext did not round-trip on Create: got %q", spoofCred.Secret)
	}
	rawSpoofRow, err := db.Raw("select secret from secret_credentials where id = ?", spoofCred.ID).First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stored, _ := rawSpoofRow["secret"].(string); stored == spoofed || !strings.HasPrefix(stored, "oroenc:v1:k1:") {
		t.Fatalf("spoofed plaintext bypassed encryption! stored=%q", stored)
	}
	foundSpoof, err := db.Use[secretCredential]().Find(ctx, spoofCred.ID)
	if err != nil || foundSpoof == nil || foundSpoof.Secret != spoofed {
		t.Fatalf("spoofed plaintext did not round-trip on Find: %#v err=%v", foundSpoof, err)
	}

	// 6. Unsupported configured field type returns ErrUnsupportedFieldType instead of silently storing plaintext
	if _, err := db.Use[badEncryptedTypeModel]().Create(ctx, &badEncryptedTypeModel{Secret: 12345}); !errors.Is(err, encrypted.ErrUnsupportedFieldType) {
		t.Fatalf("expected ErrUnsupportedFieldType for int encrypted field, got %v", err)
	}

	// 7. Non-encrypted model CreateMany stays intact and works normally
	if _, err := db.Use[secretOwner]().CreateMany(ctx, []*secretOwner{{Name: "o1"}, {Name: "o2"}}); err != nil {
		t.Fatalf("non-encrypted CreateMany failed: %v", err)
	}

	// 8. Encrypt/Decrypt backwards compatibility & EncryptWithAAD/DecryptWithAAD
	cNoAAD, err := ring.Encrypt("compat")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := ring.Decrypt(cNoAAD); err != nil || plain != "compat" {
		t.Fatalf("Encrypt/Decrypt compat failed: %q err=%v", plain, err)
	}
	cAAD, err := ring.EncryptWithAAD("bound", []byte("t:col"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ring.DecryptWithAAD(cAAD, []byte("t:other")); !errors.Is(err, encrypted.ErrDecryptionFailed) {
		t.Fatalf("expected ErrDecryptionFailed for wrong AAD, got %v", err)
	}
	if plain, err := ring.DecryptWithAAD(cAAD, []byte("t:col")); err != nil || plain != "bound" {
		t.Fatalf("EncryptWithAAD/DecryptWithAAD failed: %q err=%v", plain, err)
	}
}
