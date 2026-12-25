package calendar

import (
	"errors"
	"strings"
	"testing"
)

func mustAddresses(t *testing.T, raws ...string) []emailAddress {
	t.Helper()
	addresses := make([]emailAddress, 0, len(raws))
	for _, raw := range raws {
		address, err := parseEmailAddress(raw)
		if err != nil {
			t.Fatalf("parseEmailAddress(%q): %v", raw, err)
		}
		addresses = append(addresses, address)
	}
	return addresses
}

func TestABareAddressIsKeptAsWritten(t *testing.T) {
	longest := strings.Repeat("a", 254-len("@example.test")) + "@example.test"
	for _, raw := range []string{"ana@example.test", "Ana.B+agenda@sub.example.test", longest} {
		address, err := parseEmailAddress(raw)
		if err != nil || address.String() != raw {
			t.Errorf("parseEmailAddress(%q) = %q, %v, want it unchanged", raw, address, err)
		}
	}
}

func TestATextThatIsNotABareAddressIsRefused(t *testing.T) {
	tooLong := strings.Repeat("a", 255-len("@example.test")) + "@example.test"
	refused := []string{
		"", "ana", "ana@localhost", "@example.test", "ana@@example.test", "ana@example.test.", "ana@.example.test",
		"ana@x..test", "a(b)@example.test", `"a b"@example.test`, "a b@example.test", "Ana <ana@example.test>",
		"ana@example.test\n", tooLong,
	}
	for _, raw := range refused {
		if address, err := parseEmailAddress(raw); !errors.Is(err, errEmailAddress) {
			t.Errorf("parseEmailAddress(%q) = %q, %v, want errEmailAddress", raw, address, err)
		}
	}
}
