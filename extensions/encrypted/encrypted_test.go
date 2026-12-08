package encrypted_test

import (
	"bytes"
	"context"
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
	// Encrypt a value under k1
	cipherK1, err := ring1.Encrypt("legacy-payload")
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
