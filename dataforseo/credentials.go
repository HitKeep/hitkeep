// Package dataforseo validates team connections using the free market catalog.
package dataforseo

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"hitkeep/sso"
)

type Credentials struct {
	login    string
	password string
}

var errCredentialsUnavailable = errors.New("DataForSEO credentials unavailable")

func NewCredentials(login, password string) (Credentials, error) {
	if !validField(login, 256) || strings.Contains(login, ":") || !validField(password, 512) {
		return Credentials{}, errCredentialsUnavailable
	}
	return Credentials{login: login, password: password}, nil
}

func validField(value string, limit int) bool {
	return value != "" && len(value) <= limit && utf8.ValidString(value) &&
		strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) < 0
}

// Bind the pair to both its owner and its generation. Moving a ciphertext
// between teams or replaying it after a replacement fails authentication.
func credentialBox(key string, teamID, revision uuid.UUID) (*sso.SecretBox, error) {
	if len(strings.TrimSpace(key)) < 32 || teamID == uuid.Nil || revision == uuid.Nil {
		return nil, errCredentialsUnavailable
	}
	return sso.NewPurposeSecretBox(key, "hitkeep/dataforseo/v1/"+teamID.String()+"/"+revision.String())
}

func (c Credentials) Seal(key string, teamID, revision uuid.UUID) (string, error) {
	box, err := credentialBox(key, teamID, revision)
	if err != nil || c.login == "" || c.password == "" {
		return "", errCredentialsUnavailable
	}
	return box.Seal(c.login + ":" + c.password)
}

func OpenCredentials(key string, teamID, revision uuid.UUID, ciphertext string) (Credentials, error) {
	box, err := credentialBox(key, teamID, revision)
	if err != nil {
		return Credentials{}, errCredentialsUnavailable
	}
	pair, err := box.Open(ciphertext)
	if err != nil {
		return Credentials{}, errCredentialsUnavailable
	}
	login, password, _ := strings.Cut(pair, ":")
	return NewCredentials(login, password)
}
