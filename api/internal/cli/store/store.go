package store

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

// Kind is where a server's tokens are stored.
type Kind string

const (
	KindKeychain Kind = "keychain"
	KindFile     Kind = "file"
)

// Options say where a Store keeps one server's tokens.
type Options struct {
	// ConfigDir is gray's configuration directory, absolute; Dir must be
	// inside it. Every directory from the root down to Dir is checked
	// (checkTree).
	ConfigDir string
	Dir       string // prefs.ServerDir: absolute
	Account   string // prefs.ServerKey: the keychain entry's account
	Keychain  Keychain
	Notice    func(msg string) // one line for the user; never holds a token
	Choice    Choice           // GRAY_TOKEN_STORE: where Save puts the tokens
	// KeychainTimeout bounds each keychain call; 0 is KeychainTimeout.
	KeychainTimeout time.Duration
}

// fileStoreCheck says whether this system can keep a file private
// (fileStoreSupported); tests replace it.
var fileStoreCheck = fileStoreSupported

// A Store keeps one server's tokens. There is one source of truth per
// server (design 8.2): the record, <Dir>/store, says which store holds the
// tokens, and Load follows it and nothing else.
//
// Every write is whole: the keychain entry is replaced in one call, and a
// file is written beside its old self and renamed over it, so two gray
// commands reading and writing at once never see part of a record. Save and
// Delete change more than one thing, so callers that may run at once hold
// the server's lock around them (Task 4).
type Store struct {
	o Options
}

// Open returns the Store o describes. It touches nothing until it is used.
func Open(o Options) *Store { return &Store{o: o} }

// Kind reports which store the record names, and whether there is a record
// at all. A record naming neither is ErrCorrupt.
func (s *Store) Kind() (k Kind, recorded bool, err error) {
	if err := s.check(); err != nil {
		return "", false, err
	}
	if err := checkTree(s.o.ConfigDir, s.o.Dir); err != nil {
		return "", false, err
	}
	path := s.path(recordFile)
	data, err := readPrivate(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	switch k := Kind(strings.TrimSuffix(string(data), "\n")); k {
	case KindKeychain, KindFile:
		return k, true, nil
	}
	return "", false, fmt.Errorf("%s: %w", path, ErrCorrupt)
}

// Load returns the stored tokens, from the store the record names. With no
// record, or no tokens where it points, ok is false: not signed in. A
// keychain that cannot be read is an error; the file is not read instead.
//
// The record must name this Store's server (<Dir>/server holds its
// Account): a record that names another, or none, is ErrCorrupt, and its
// tokens are not read, since they and their token endpoint could have been
// put there by anyone.
func (s *Store) Load() (t Tokens, ok bool, err error) {
	k, recorded, err := s.Kind()
	if err != nil || !recorded {
		return Tokens{}, false, err
	}
	if err := s.checkServer(); err != nil {
		return Tokens{}, false, err
	}
	var data []byte
	where := s.path(tokensFile)
	switch k {
	case KindKeychain:
		v, err := s.keychain().Get(KeychainService, s.o.Account)
		if errors.Is(err, ErrNotInKeychain) {
			return Tokens{}, false, nil
		}
		if err != nil {
			return Tokens{}, false, fmt.Errorf("the keychain could not be read: %w", err)
		}
		data, where = []byte(v), "the keychain entry for "+s.o.Account
	case KindFile:
		if err := fileStoreCheck(); err != nil {
			return Tokens{}, false, err
		}
		data, err = readPrivate(where)
		if errors.Is(err, fs.ErrNotExist) {
			return Tokens{}, false, nil
		}
		if err != nil {
			return Tokens{}, false, err
		}
	}
	t, err = decodeTokens(where, data, s.o.Account)
	if err != nil {
		return Tokens{}, false, err
	}
	return t, true, nil
}

// Save stores t, replacing what was stored. Under ChooseFile it writes the
// file and never calls the keychain; under ChooseKeychain it writes the
// keychain, and a machine without one is an error. Either moves a sign-in
// recorded in the other store, removing the old copy. Otherwise:
//
//   - Recorded "file": the file.
//   - Recorded "keychain", or no record (or one that cannot be read, so
//     that gray login can always store a sign-in): the keychain. When there
//     is no record yet, "keychain" is recorded after the entry is written.
//   - When the keychain does not exist here (ErrKeychainUnavailable), and
//     only then: the file, then the record "file", and a notice naming the
//     file. If the keychain was recorded, its old entry is removed as well.
//   - A keychain that exists and refuses is an error: nothing moves to a
//     file the user did not choose, and the record is unchanged.
//
// The directories on the way are checked (checkTree), and the server's is
// made 0700, first. Temporary files a gray that died while saving left
// behind are removed (cleanTemps). A file is written only where the file
// store is supported (fileStoreSupported). When the sign-in moves from one
// store to the other, an old copy that cannot be removed is reported. No
// error or notice holds a token.
func (s *Store) Save(t Tokens) error {
	if err := s.check(); err != nil {
		return err
	}
	value, err := encodeTokens(t, s.o.Account)
	if err != nil {
		return err
	}
	k, recorded, err := s.Kind()
	if err != nil {
		recorded = false
	}
	if err := ensureDir(s.o.ConfigDir, s.o.Dir); err != nil {
		return err
	}
	_ = cleanTemps(s.o.Dir) // best effort; Delete reports what it cannot remove
	switch s.o.Choice {
	case ChooseFile:
		return s.saveChosenFile(value, k, recorded)
	case ChooseKeychain:
		return s.saveChosenKeychain(t, value, k, recorded)
	}
	if recorded && k == KindFile {
		if err := fileStoreCheck(); err != nil {
			return err
		}
		if err := writePrivate(s.o.Dir, tokensFile, value); err != nil {
			return err
		}
		return s.fixServer()
	}

	kerr := s.keychain().Set(KeychainService, s.o.Account, string(value))
	if kerr == nil {
		if recorded {
			return s.fixServer()
		}
		if err := s.record(KindKeychain); err != nil {
			return err
		}
		// A tokens.json an older state left behind is no copy to keep.
		s.removedOldFile()
		return nil
	}
	if errors.Is(kerr, ErrKeychainTimedOut) {
		return keychainTimedOut(kerr, recorded)
	}
	if !errors.Is(kerr, ErrKeychainUnavailable) {
		msg := redact(kerr.Error(), string(value), base64.StdEncoding.EncodeToString(value), t.Access.Reveal(), t.Refresh.Reveal())
		if recorded {
			return fmt.Errorf("the keychain refused to store the new sign-in: %s", msg)
		}
		return fmt.Errorf("the keychain refused to store the sign-in: %s; nothing was stored", msg)
	}

	if err := fileStoreCheck(); err != nil {
		return fmt.Errorf("no keychain is available here, and %w", err)
	}
	if err := writePrivate(s.o.Dir, tokensFile, value); err != nil {
		return err
	}
	if err := s.record(KindFile); err != nil {
		return err
	}
	path := s.path(tokensFile)
	if recorded {
		s.removedOldEntry() // the old tokens; the keychain is gone, most likely
		s.notice("note: the keychain is no longer available; your sign-in is now stored in " + path + ", readable only by you")
	} else {
		s.notice("note: no keychain is available; your sign-in is stored in " + path + ", readable only by you")
	}
	return nil
}

// Delete removes every copy of the tokens, the keychain entry and the file,
// whatever the record says, and then the record. With nothing stored it
// does nothing and returns nil. A copy that cannot be removed is an error,
// and the record is then kept. A keychain that does not exist here holds
// nothing, unless the record says it does: then the error says so.
//
// When the record says the file holds the tokens, a keychain that refuses
// or does not answer is told in a notice, not an error: the keychain was
// only being checked for an old copy, and the sign-in itself is removed.
// Temporary files a gray that died while saving left behind, which can hold
// whole records, are removed too.
func (s *Store) Delete() error {
	if err := s.check(); err != nil {
		return err
	}
	if err := checkTree(s.o.ConfigDir, s.o.Dir); err != nil {
		return err
	}
	k, recorded, kindErr := s.Kind()
	inKeychain := kindErr == nil && recorded && k == KindKeychain
	inFile := kindErr == nil && recorded && k == KindFile
	var errs []error
	var err error
	if s.o.Choice != ChooseFile || inKeychain {
		// Under ChooseFile the keychain is left alone, unless the record
		// says the tokens are there.
		err = s.keychain().Delete(KeychainService, s.o.Account)
	}
	switch {
	case err == nil, errors.Is(err, ErrNotInKeychain):
	case errors.Is(err, ErrKeychainUnavailable) && !inKeychain:
	case inFile:
		s.notice("note: the keychain could not be checked for an old copy of this sign-in (" + err.Error() + ")")
	default:
		errs = append(errs, fmt.Errorf("removing the sign-in from the keychain: %w", err))
	}
	if err := removeFile(s.path(tokensFile)); err != nil {
		errs = append(errs, err)
	}
	if err := cleanTemps(s.o.Dir); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return removeFile(s.path(recordFile))
}

// record writes the record, after the tokens: an interruption leaves at
// worst stored tokens with no record, which Load reports as not signed in.
func (s *Store) record(k Kind) error {
	if err := writePrivate(s.o.Dir, serverFile, []byte(s.o.Account+"\n")); err != nil {
		return err
	}
	return writePrivate(s.o.Dir, recordFile, []byte(string(k)+"\n"))
}

// saveChosenFile is Save under ChooseFile.
func (s *Store) saveChosenFile(value []byte, k Kind, recorded bool) error {
	if err := fileStoreCheck(); err != nil {
		return err
	}
	if err := writePrivate(s.o.Dir, tokensFile, value); err != nil {
		return err
	}
	if recorded && k == KindFile {
		return s.fixServer()
	}
	if err := s.record(KindFile); err != nil {
		return err
	}
	path := s.path(tokensFile)
	if recorded && k == KindKeychain {
		s.removedOldEntry() // the old tokens
		s.notice("note: as " + EnvTokenStore + "=file asks, your sign-in is now stored in " + path + ", readable only by you")
	} else {
		s.notice("note: as " + EnvTokenStore + "=file asks, your sign-in is stored in " + path + ", readable only by you")
	}
	return nil
}

// saveChosenKeychain is Save under ChooseKeychain.
func (s *Store) saveChosenKeychain(t Tokens, value []byte, k Kind, recorded bool) error {
	if kerr := s.keychain().Set(KeychainService, s.o.Account, string(value)); kerr != nil {
		if errors.Is(kerr, ErrKeychainTimedOut) {
			return keychainTimedOut(kerr, recorded)
		}
		msg := redact(kerr.Error(), string(value), base64.StdEncoding.EncodeToString(value), t.Access.Reveal(), t.Refresh.Reveal())
		outcome := "nothing was stored"
		if recorded {
			outcome = "the new sign-in was not stored"
		}
		if errors.Is(kerr, ErrKeychainUnavailable) {
			return fmt.Errorf("%s=keychain, but no keychain is available here (%s); %s", EnvTokenStore, msg, outcome)
		}
		return fmt.Errorf("the keychain refused to store the sign-in: %s; %s", msg, outcome)
	}
	if recorded && k == KindKeychain {
		return s.fixServer()
	}
	if err := s.record(KindKeychain); err != nil {
		return err
	}
	s.removedOldFile() // a copy in the file is no copy to keep
	return nil
}

// keychainTimedOut is Save's error for a keychain that did not answer. Its
// text holds nothing of the keychain's, so it needs no redaction.
func keychainTimedOut(err error, recorded bool) error {
	if recorded {
		return fmt.Errorf("the keychain did not store the new sign-in: %w", err)
	}
	return fmt.Errorf("the keychain did not store the sign-in: %w; nothing was stored", err)
}

// removedOldEntry removes the keychain's copy of a sign-in that has moved
// to the file, and tells the person if it could not.
func (s *Store) removedOldEntry() {
	if err := s.keychain().Delete(KeychainService, s.o.Account); err != nil && !errors.Is(err, ErrNotInKeychain) {
		s.notice("note: the old copy of this sign-in in the keychain could not be removed (" + err.Error() +
			"); remove the entry for " + s.o.Account + " under \"" + KeychainService + "\" yourself")
	}
}

// removedOldFile removes the file's copy of a sign-in that has moved to the
// keychain, and tells the person if it could not.
func (s *Store) removedOldFile() {
	if err := removeFile(s.path(tokensFile)); err != nil {
		s.notice("note: the old copy of this sign-in in " + s.path(tokensFile) + " could not be removed (" + err.Error() +
			"); remove it yourself")
	}
}

// checkServer refuses a record that does not name this Store's server.
func (s *Store) checkServer() error {
	path := s.path(serverFile)
	data, err := readPrivate(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s is missing, so the stored sign-in is not known to be for %s: %w", path, s.o.Account, ErrCorrupt)
	case err != nil:
		return err
	case string(data) != s.o.Account+"\n":
		return fmt.Errorf("%s names another server than %s: %w", path, s.o.Account, ErrCorrupt)
	}
	return nil
}

// fixServer rewrites <Dir>/server if it does not name this Store's server,
// so that a save, such as gray login's, repairs what checkServer refuses.
func (s *Store) fixServer() error {
	if data, err := readPrivate(s.path(serverFile)); err == nil && string(data) == s.o.Account+"\n" {
		return nil
	}
	return writePrivate(s.o.Dir, serverFile, []byte(s.o.Account+"\n"))
}

// Ready checks, cheaply and without asking the person anything, that a
// sign-in saved now could be kept: the directories on the way are sound;
// under GRAY_TOKEN_STORE=keychain, a keychain exists here (Prober); and
// where the file would be used, the file store is supported. gray login
// calls it before the browser opens, so that a sign-in it could not keep
// is refused before identity spends a code on it. A keychain that exists
// but refuses, as a locked one does, is found out only by Save.
func (s *Store) Ready() error {
	if err := s.check(); err != nil {
		return err
	}
	if err := checkTree(s.o.ConfigDir, s.o.Dir); err != nil {
		return err
	}
	if s.o.Choice == ChooseFile {
		return fileStoreCheck() // the keychain is never asked
	}
	var probe error
	if p, ok := s.o.Keychain.(Prober); ok {
		probe = p.Probe()
	}
	switch s.o.Choice {
	case ChooseKeychain:
		if probe == nil {
			return nil
		}
		why := ""
		if probe.Error() != ErrKeychainUnavailable.Error() {
			why = " (" + probe.Error() + ")"
		}
		return fmt.Errorf("%s=keychain, but no keychain is available here%s; set %s=file to keep the sign-in in a file: %w",
			EnvTokenStore, why, EnvTokenStore, ErrKeychainUnavailable)
	}
	if errors.Is(probe, ErrKeychainUnavailable) {
		if err := fileStoreCheck(); err != nil {
			return fmt.Errorf("no keychain is available here, and %w", err)
		}
	}
	return nil
}

// TokensPath is where the file store keeps the tokens.
func (s *Store) TokensPath() string { return s.path(tokensFile) }

func (s *Store) check() error {
	if !filepath.IsAbs(s.o.ConfigDir) {
		return fmt.Errorf("store: the configuration directory must be an absolute path, not %q", s.o.ConfigDir)
	}
	if !filepath.IsAbs(s.o.Dir) {
		return fmt.Errorf("store: the server's directory must be an absolute path, not %q", s.o.Dir)
	}
	if s.o.Account == "" {
		return errors.New("store: no keychain account")
	}
	return nil
}

func (s *Store) path(name string) string { return filepath.Join(s.o.Dir, name) }

// keychain is the Store's keychain, each call bounded by its timeout.
func (s *Store) keychain() Keychain {
	k := s.o.Keychain
	if k == nil {
		k = missingKeychain{}
	}
	d := s.o.KeychainTimeout
	if d <= 0 {
		d = KeychainTimeout
	}
	return boundedKeychain{k: k, d: d}
}

func (s *Store) notice(msg string) {
	if s.o.Notice != nil {
		s.o.Notice(msg)
	}
}

// missingKeychain stands in for a Keychain the caller did not give: it
// refuses every call, so that nothing is moved to a file by mistake.
type missingKeychain struct{}

var errNoKeychainGiven = errors.New("store: no keychain was given")

func (missingKeychain) Get(string, string) (string, error) { return "", errNoKeychainGiven }
func (missingKeychain) Set(string, string, string) error   { return errNoKeychainGiven }
func (missingKeychain) Delete(string, string) error        { return errNoKeychainGiven }

// redact replaces each secret in msg with "[redacted]".
func redact(msg string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, redacted)
		}
	}
	return msg
}
