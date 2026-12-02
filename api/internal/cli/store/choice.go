package store

import (
	"fmt"
	"strings"
)

// EnvTokenStore is the environment variable that chooses where tokens are
// stored: "file", "keychain", or unset.
const EnvTokenStore = "GRAY_TOKEN_STORE"

// Choice is where the person asked for a server's tokens to be stored.
type Choice string

const (
	// ChooseAuto, GRAY_TOKEN_STORE unset or empty: the keychain where one
	// exists, and the file only where none does. A keychain that exists and
	// refuses is an error, never a reason to use the file.
	ChooseAuto Choice = ""
	// ChooseFile: the private file, and never the keychain. For a machine
	// whose keychain cannot be unlocked here, as over SSH.
	ChooseFile Choice = "file"
	// ChooseKeychain: the keychain; a machine without one is an error.
	ChooseKeychain Choice = "keychain"
)

// ParseChoice reads GRAY_TOKEN_STORE's value, ignoring case and spaces
// around it. Its error never repeats the value.
func ParseChoice(v string) (Choice, error) {
	switch c := Choice(strings.ToLower(strings.TrimSpace(v))); c {
	case ChooseAuto, ChooseFile, ChooseKeychain:
		return c, nil
	}
	return "", fmt.Errorf(`%s must be "file" or "keychain", or unset to use the keychain where there is one`, EnvTokenStore)
}
