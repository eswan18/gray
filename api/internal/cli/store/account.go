package store

import (
	"encoding/json"
	"errors"
	"io/fs"
)

// Account is the account last signed in to a server, as gray login
// confirmed it with the server: no secret. It is kept beside the tokens and
// outlives logout, so that the next gray login can say when another
// account signs in (the only sign of a sign-in as the wrong person).
type Account struct {
	ID   string `json:"id"`   // the server's id of the user
	Name string `json:"name"` // the name gray shows for it
}

// SaveAccount records a as the account last signed in.
func (s *Store) SaveAccount(a Account) error {
	if err := s.check(); err != nil {
		return err
	}
	if err := ensureDir(s.o.ConfigDir, s.o.Dir); err != nil {
		return err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return writePrivate(s.o.Dir, accountFile, append(data, '\n'))
}

// LastAccount returns the account last signed in, and whether one is
// recorded. A record that cannot be read as one counts as none: it says
// nothing about who signed in.
func (s *Store) LastAccount() (Account, bool, error) {
	if err := s.check(); err != nil {
		return Account{}, false, err
	}
	if err := checkTree(s.o.ConfigDir, s.o.Dir); err != nil {
		return Account{}, false, err
	}
	data, err := readPrivate(s.path(accountFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Account{}, false, nil
	}
	if err != nil {
		return Account{}, false, err
	}
	var a Account
	if json.Unmarshal(data, &a) != nil || a.ID == "" {
		return Account{}, false, nil
	}
	return a, true, nil
}

// ForgetAccount removes the record of the account last signed in, which
// Delete keeps (gray logout --forget). None recorded is no error.
func (s *Store) ForgetAccount() error {
	if err := s.check(); err != nil {
		return err
	}
	if err := checkTree(s.o.ConfigDir, s.o.Dir); err != nil {
		return err
	}
	return removeFile(s.path(accountFile))
}
