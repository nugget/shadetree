package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
)

const testHost = "workshop.example"
const testOrigin = "https://" + testHost

type optionsJSON struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		RP        struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"rp"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Selection struct {
			Resident     string `json:"residentKey"`
			Verification string `json:"userVerification"`
		} `json:"authenticatorSelection"`
		Verification string `json:"userVerification"`
	} `json:"publicKey"`
}

// Produce synthetic WebAuthn responses with standard ES256 signatures.
// The server runs the same verification as for a physical authenticator.
type testKeyPair struct {
	id           []byte
	private      *ecdsa.PrivateKey
	handle       string
	origin, host string
	flags        byte
	count        uint32
}

func generatePasskey(t *testing.T) *testKeyPair {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// User present, verified and backed up. Synced passkeys may keep a zero counter.
	id := make([]byte, 32)
	rand.Read(id)
	return &testKeyPair{id: id, private: key, host: testHost, origin: testOrigin, flags: 0x1d}
}

func cborValue(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := webauthncbor.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (k *testKeyPair) response(t *testing.T, opts optionsJSON, register bool) map[string]any {
	t.Helper()
	enc := base64.RawURLEncoding.EncodeToString
	rp := sha256.Sum256([]byte(k.host))
	data := binary.BigEndian.AppendUint32(append(rp[:], k.flags), k.count)
	kind := "webauthn.get"
	if register {
		kind = "webauthn.create"
	}
	client, err := json.Marshal(map[string]string{"type": kind, "origin": k.origin, "challenge": opts.PublicKey.Challenge})
	if err != nil {
		t.Fatal(err)
	}
	response := map[string]string{"clientDataJSON": enc(client)}
	if register {
		if opts.PublicKey.Selection.Resident != "required" || opts.PublicKey.Selection.Verification != "required" {
			t.Fatal("expected verified discoverable credentials")
		}
		k.handle = opts.PublicKey.User.ID
		point, err := k.private.PublicKey.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		cose := cborValue(t, map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})
		data[32] |= 0x40
		data = append(data, make([]byte, 16)...)
		if len(k.id) != 32 {
			t.Fatal("invalid synthetic credential ID")
		}
		data = binary.BigEndian.AppendUint16(data, 32)
		data = append(data, k.id...)
		data = append(data, cose...)
		response["attestationObject"] = enc(cborValue(t, map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data}))
	} else {
		if opts.PublicKey.Verification != "required" {
			t.Fatal("login must verify the user")
		}
		hash := sha256.Sum256(client)
		signed := sha256.Sum256(append(data, hash[:]...))
		signature, err := ecdsa.SignASN1(rand.Reader, k.private, signed[:])
		if err != nil {
			t.Fatal(err)
		}
		response["authenticatorData"] = enc(data)
		response["signature"] = enc(signature)
		response["userHandle"] = k.handle
	}
	return map[string]any{"type": "public-key", "id": enc(k.id), "rawId": enc(k.id), "response": response, "clientExtensionResults": map[string]any{}}
}
