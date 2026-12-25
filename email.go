package calendar

import (
	"errors"
	"net/mail"
	"strings"
)

const maxEmailBytes = 254

var errEmailAddress = errors.New("the text is not a bare email address")

type emailAddress struct {
	text string
}

func parseEmailAddress(raw string) (emailAddress, error) {
	if len(raw) > maxEmailBytes {
		return emailAddress{}, errEmailAddress
	}
	parsed, err := mail.ParseAddress(raw)
	if err != nil || parsed.Address != raw {
		return emailAddress{}, errEmailAddress
	}
	_, domain, _ := strings.Cut(raw, "@")
	if !strings.Contains(domain, ".") || strings.HasSuffix(domain, ".") {
		return emailAddress{}, errEmailAddress
	}
	return emailAddress{text: raw}, nil
}

func (a emailAddress) String() string {
	return a.text
}

func addressTexts(addresses []emailAddress) []string {
	texts := make([]string, 0, len(addresses))
	for _, address := range addresses {
		texts = append(texts, address.String())
	}
	return texts
}
