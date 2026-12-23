// Package passkey verifies discoverable WebAuthn credentials for one HTTPS
// origin. Callers bind each challenge to the initiating browser and consume
// it once. Only verified results belong in persistent storage.
package passkey

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/nugget/shadetree/internal/site"
)

// Lifetime bounds an unfinished registration or login.
const Lifetime = 5 * time.Minute

// Site is the immutable verification policy shared by requests to one installation.
type Site struct {
	origin   string
	verifier *webauthn.WebAuthn
}

// New requires a canonical HTTPS origin with a DNS hostname. Derive it
// from operator configuration only. A blank origin disables browser access
// and returns a nil site without error.
func New(origin string) (*Site, error) {
	if origin == "" {
		return nil, nil
	}
	bad := errors.New("expected a lowercase HTTPS origin with a DNS name and optional nondefault port")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || origin != "https://"+u.Host || u.Host != strings.ToLower(u.Host) ||
		strings.HasSuffix(u.Host, ":") || u.Hostname() == "" {
		return nil, bad
	}
	// The library validates the RP ID. Accept only canonical DNS spelling
	// here so browsers can send the configured origin back verbatim.
	for _, c := range u.Hostname() {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '.' {
			return nil, bad
		}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || n == 443 || port[0] == '0' {
			return nil, bad
		}
	}
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: Lifetime}
	verifier, err := webauthn.New(&webauthn.Config{
		RPID: u.Hostname(), RPDisplayName: site.DefaultName, RPOrigins: []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired},
		Timeouts:               webauthn.TimeoutsConfig{Registration: timeout, Login: timeout},
	})
	if err != nil {
		return nil, bad
	}
	return &Site{origin, verifier}, nil
}

// Origin returns the exact browser origin allowed by the operator.
func (s *Site) Origin() string { return s.origin }

// RP returns the hostname that scopes passkeys, without a port.
func (s *Site) RP() string { return s.verifier.Config.RPID }

// Credential contains the public verification material for a single key.
// Persist the latest counter and flags after a successful assertion.
type Credential struct {
	ID, PublicKey []byte
	Counter       uint32
	Flags         byte
}

func credential(c *webauthn.Credential) Credential {
	return Credential{c.ID, c.PublicKey, c.Authenticator.SignCount, byte(c.Flags.ProtocolValue())}
}

type account struct {
	handle []byte
	name   string
	keys   []webauthn.Credential
}

func (a account) WebAuthnID() []byte                         { return a.handle }
func (a account) WebAuthnName() string                       { return a.name }
func (a account) WebAuthnDisplayName() string                { return a.name }
func (a account) WebAuthnCredentials() []webauthn.Credential { return a.keys }

// Challenge holds private, short-lived verification state. Never send it
// to a client or reuse it, even after a failed attempt.
type Challenge struct {
	site *Site
	data *webauthn.SessionData
}

// Enroll returns browser creation options and a challenge bound to the
// account's stable random handle. Exclude existing credential IDs when
// adding a key. Recovery may replace a key in the same provider. The
// installation name is display text only and does not change the RP ID.
func (s *Site) Enroll(handle []byte, name string, exclude [][]byte, installation string) (json.RawMessage, Challenge, error) {
	descriptors := make([]protocol.CredentialDescriptor, len(exclude))
	for i, id := range exclude {
		descriptors[i] = protocol.CredentialDescriptor{Type: protocol.PublicKeyCredentialType, CredentialID: id}
	}
	options, state, err := s.verifier.BeginRegistration(account{handle: handle, name: name},
		webauthn.WithRegistrationRelyingPartyName(installation),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithExclusions(descriptors))
	if err != nil {
		return nil, Challenge{}, errors.New("cannot begin registration")
	}
	data, err := json.Marshal(options)
	return data, Challenge{s, state}, err
}

// Register verifies the browser's PublicKeyCredential JSON against the
// original registration challenge and account. A false result grants nothing.
func (c Challenge) Register(handle, raw []byte) (Credential, bool) {
	response, err := protocol.ParseCredentialCreationResponseBytes(raw)
	if err != nil || c.data == nil || len(c.data.UserID) == 0 || !bytes.Equal(c.data.UserID, handle) {
		return Credential{}, false
	}
	key, err := c.site.verifier.CreateCredential(account{handle: handle}, *c.data, response)
	if err != nil || !bytes.Equal(response.RawID, key.ID) || !key.Flags.UserVerified ||
		(key.Extensions.RK != nil && !*key.Extensions.RK) {
		return Credential{}, false
	}
	return credential(key), true
}

// Login returns username-free request options and the matching challenge.
func (s *Site) Login() (json.RawMessage, Challenge, error) {
	options, state, err := s.verifier.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, Challenge{}, errors.New("cannot begin login")
	}
	data, err := json.Marshal(options)
	return data, Challenge{s, state}, err
}

// Assertion is an untrusted login attempt until [Assertion.Verify] succeeds.
type Assertion struct {
	challenge Challenge
	response  *protocol.ParsedCredentialAssertionData
}

// Parse reads the browser's assertion JSON. A false result ends this challenge.
func (c Challenge) Parse(raw []byte) (Assertion, bool) {
	a, err := protocol.ParseCredentialRequestResponseBytes(raw)
	if err != nil || c.data == nil || len(c.data.UserID) != 0 || len(a.Response.UserHandle) != 32 {
		return Assertion{}, false
	}
	return Assertion{c, a}, true
}

// ID returns the claimed credential ID for lookup only.
func (a Assertion) ID() []byte { return a.response.RawID }

// Verify requires the stored owner's handle and current credential from
// the same installation. Persist the result under the same lock as the read.
// Zero counters are valid for authenticators that never count assertions.
func (a Assertion) Verify(handle []byte, key Credential) (Credential, bool) {
	lookup := func(id, user []byte) (webauthn.User, error) {
		if !bytes.Equal(handle, user) || !bytes.Equal(id, key.ID) {
			return nil, errors.New("credential mismatch")
		}
		stored := webauthn.Credential{ID: key.ID, PublicKey: key.PublicKey,
			Flags:         webauthn.NewCredentialFlags(protocol.AuthenticatorFlags(key.Flags)),
			Authenticator: webauthn.Authenticator{SignCount: key.Counter}}
		return account{handle: handle, keys: []webauthn.Credential{stored}}, nil
	}
	_, verified, err := a.challenge.site.verifier.ValidatePasskeyLogin(lookup, *a.challenge.data, a.response)
	if err != nil || verified.Authenticator.CloneWarning {
		return Credential{}, false
	}
	return credential(verified), true
}
