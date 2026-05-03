package auth

import (
	"crypto/ed25519"
	"fmt"
	"strings"
	"time"

	"github.com/biscuit-auth/biscuit-go/v2"
	"github.com/biscuit-auth/biscuit-go/v2/parser"
)

type Issuer struct {
	priv ed25519.PrivateKey
}

func NewIssuer(priv ed25519.PrivateKey) *Issuer {
	return &Issuer{priv: priv}
}

// IssueDeviceToken mints a biscuit declaring the holder is `deviceID` and
// is permitted to invoke each capability in `capabilities`. The token also
// carries an expiry check enforced at verification time.
func (i *Issuer) IssueDeviceToken(deviceID string, capabilities []string, ttl time.Duration) ([]byte, error) {
	expiresAt := time.Now().Add(ttl).UTC()

	src := &strings.Builder{}
	fmt.Fprintf(src, "device(\"%s\");\n", escape(deviceID))
	for _, c := range capabilities {
		fmt.Fprintf(src, "capability(\"%s\");\n", escape(c))
	}
	fmt.Fprintf(src, "check if time($t), $t < %s;\n", expiresAt.Format(time.RFC3339))

	block, err := parser.FromStringBlock(src.String())
	if err != nil {
		return nil, fmt.Errorf("parse authority block: %w", err)
	}

	builder := biscuit.NewBuilder(i.priv)
	if err := builder.AddBlock(block); err != nil {
		return nil, fmt.Errorf("add authority block: %w", err)
	}
	tok, err := builder.Build()
	if err != nil {
		return nil, fmt.Errorf("build token: %w", err)
	}
	return tok.Serialize()
}

// escape doubles any `"` in a string literal that's about to be embedded
// in a Datalog source string. Device IDs and capability names should be
// alnum + dot + dash by convention, but defend in depth.
func escape(s string) string {
	return strings.ReplaceAll(s, `"`, `\"`)
}
