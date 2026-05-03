package auth

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/biscuit-auth/biscuit-go/v2"
	"github.com/biscuit-auth/biscuit-go/v2/parser"
)

// Attenuate appends a block to an existing biscuit that further restricts
// it. Pass the capabilities the resulting token may invoke (a subset of
// what the input already permits) and an optional shorter expiry.
//
// Attenuation is a narrowing operation: the resulting token cannot grant
// any capability the input lacked. Biscuit's append-only block model
// enforces this — the verifier evaluates checks from every block.
func Attenuate(token []byte, allowedCapabilities []string, ttl time.Duration) ([]byte, error) {
	b, err := biscuit.Unmarshal(token)
	if err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}

	src := &strings.Builder{}
	src.WriteString("// attenuation block\n")
	if ttl != 0 {
		expiresAt := time.Now().Add(ttl).UTC()
		fmt.Fprintf(src, "check if time($t), $t < %s;\n", expiresAt.Format(time.RFC3339))
	}
	if len(allowedCapabilities) > 0 {
		// Restricts which operation (verifier-side fact) the token can
		// authorize. Operation must appear in the allowlist AND the
		// token's own capability(...) facts must include it (enforced
		// by the verifier's `allow if`).
		quoted := make([]string, len(allowedCapabilities))
		for i, c := range allowedCapabilities {
			quoted[i] = `"` + escape(c) + `"`
		}
		fmt.Fprintf(src, "check if operation($c), [%s].contains($c);\n",
			strings.Join(quoted, ","))
	}

	block, err := parser.FromStringBlock(src.String())
	if err != nil {
		return nil, fmt.Errorf("parse attenuation block: %w", err)
	}
	bb := b.CreateBlock()
	if err := bb.AddBlock(block); err != nil {
		return nil, fmt.Errorf("add attenuation block: %w", err)
	}

	b2, err := b.Append(rand.Reader, bb.Build())
	if err != nil {
		return nil, fmt.Errorf("append: %w", err)
	}
	return b2.Serialize()
}
