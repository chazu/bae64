package auth

import (
	"crypto/ed25519"
	"fmt"
	"strings"
	"time"

	"github.com/biscuit-auth/biscuit-go/v2"
	"github.com/biscuit-auth/biscuit-go/v2/parser"
)

type Verifier struct {
	pub ed25519.PublicKey
}

func NewVerifier(pub ed25519.PublicKey) *Verifier {
	return &Verifier{pub: pub}
}

// Parse verifies the token's signature against the verifier's public key
// and returns the decoded biscuit. A valid signature does not yet imply
// authorization; callers must Authorize for a (device, capability) pair.
func (v *Verifier) Parse(token []byte) (*biscuit.Biscuit, error) {
	b, err := biscuit.Unmarshal(token)
	if err != nil {
		return nil, fmt.Errorf("unmarshal token: %w", err)
	}
	if _, err := b.Authorizer(v.pub); err != nil {
		return nil, fmt.Errorf("verify signature: %w", err)
	}
	return b, nil
}

// Authorize asserts the token is valid and grants `capability` to `deviceID`
// at the current time. Returns nil on success or a descriptive error.
func (v *Verifier) Authorize(token []byte, deviceID, capability string) error {
	b, err := biscuit.Unmarshal(token)
	if err != nil {
		return fmt.Errorf("unmarshal: %w", err)
	}
	authzr, err := b.Authorizer(v.pub)
	if err != nil {
		return fmt.Errorf("signature: %w", err)
	}

	src := &strings.Builder{}
	fmt.Fprintf(src, "time(%s);\n", time.Now().UTC().Format(time.RFC3339))
	// `operation(C)` is the authorizer-side fact stating which capability is
	// being invoked right now. Attenuation blocks restrict which operations
	// are allowed by checking against this; without it, a check on the
	// token's own capability(...) facts would be vacuous because tokens
	// typically declare multiple capabilities.
	fmt.Fprintf(src, "operation(\"%s\");\n", escape(capability))
	fmt.Fprintf(src, "allow if device(\"%s\"), capability(\"%s\"), operation(\"%s\");\n",
		escape(deviceID), escape(capability), escape(capability))

	a, err := parser.FromStringAuthorizer(src.String())
	if err != nil {
		return fmt.Errorf("parse authorizer: %w", err)
	}
	authzr.AddAuthorizer(a)

	if err := authzr.Authorize(); err != nil {
		return fmt.Errorf("authorize: %w", err)
	}
	return nil
}
