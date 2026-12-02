package signin_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/signin"
)

// shown is everything an error could put on a screen: each error in its
// chain, under the verbs a caller might use.
func shown(err error) []string {
	var out []string
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		out = append(out, e.Error(), fmt.Sprintf("%v", e), fmt.Sprintf("%+v", e), fmt.Sprintf("%#v", e),
			fmt.Sprintf("%q", e), fmt.Sprintf("%x", e))
		switch u := e.(type) {
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, x := range u.Unwrap() {
				walk(x)
			}
		}
	}
	walk(err)
	return out
}

// echoSecrets answers the token endpoint with an error quoting everything
// the request carried.
func echoSecrets(status int) func(http.ResponseWriter, *http.Request, func() page) {
	return func(w http.ResponseWriter, r *http.Request, _ func() page) {
		jsonAnswer(status, map[string]any{"error": "invalid_request", "error_description": r.PostForm.Encode() +
			" " + r.PostForm.Get("refresh_token") + " " + r.PostForm.Get("code") + " " + r.PostForm.Get("code_verifier")})(w, "")
	}
}

func TestNoTokenInAnyError(t *testing.T) {
	type outcome struct {
		err     error
		notices []string
		secrets map[string]string
	}
	sessionCase := func(t *testing.T, prepare func(f *sessionFixture, p *identityProxy) func(*signin.SessionOptions),
		call func(s *signin.Session, seed string) error) outcome {
		idp := newIDP(t)
		p := newIdentityProxy(t, idp)
		f := newSessionFixture(t, idp, p.URL)
		seed := f.seed(t, 30*time.Second)
		mod := prepare(f, p)
		var opts []func(*signin.SessionOptions)
		if mod != nil {
			opts = append(opts, mod)
		}
		err := call(f.session(opts...), seed.Access.Reveal())
		secrets := map[string]string{"access": seed.Access.Reveal(), "refresh": seed.Refresh.Reveal()}
		if now, ok, lerr := f.store().Load(); lerr == nil && ok {
			secrets["stored access"], secrets["stored refresh"] = now.Access.Reveal(), now.Refresh.Reveal()
		}
		return outcome{err: err, notices: f.notices.all(), secrets: secrets}
	}
	token := func(s *signin.Session, _ string) error { _, err := s.Token(context.Background()); return err }
	renew := func(s *signin.Session, seed string) error { _, err := s.Renew(context.Background(), seed); return err }
	twice := func(s *signin.Session, _ string) error {
		_, _ = s.Token(context.Background())
		_, err := s.Token(context.Background())
		return err
	}

	cases := map[string]func(t *testing.T) outcome{
		"invalid_grant": func(t *testing.T) outcome {
			return sessionCase(t, func(f *sessionFixture, _ *identityProxy) func(*signin.SessionOptions) {
				f.idp.FailToken(http.StatusBadRequest, "invalid_grant")
				return nil
			}, token)
		},
		"an error quoting the request": func(t *testing.T) outcome {
			return sessionCase(t, func(_ *sessionFixture, p *identityProxy) func(*signin.SessionOptions) {
				p.setToken(echoSecrets(http.StatusBadRequest))
				return nil
			}, token)
		},
		"a 503 quoting the request, renewed": func(t *testing.T) outcome {
			return sessionCase(t, func(_ *sessionFixture, p *identityProxy) func(*signin.SessionOptions) {
				p.setToken(echoSecrets(http.StatusServiceUnavailable))
				return nil
			}, renew)
		},
		"the answer lost, asked twice": func(t *testing.T) outcome {
			return sessionCase(t, func(_ *sessionFixture, p *identityProxy) func(*signin.SessionOptions) {
				p.setToken(dropAnswer)
				return nil
			}, twice)
		},
		"the lock held": func(t *testing.T) outcome {
			return sessionCase(t, func(f *sessionFixture, _ *identityProxy) func(*signin.SessionOptions) {
				unlock := takeLock(t, filepath.Join(f.dir, "lock"))
				t.Cleanup(func() { _ = unlock() })
				return func(o *signin.SessionOptions) { o.LockWait = time.Nanosecond }
			}, token)
		},
		"no lock": func(t *testing.T) outcome {
			return sessionCase(t, func(*sessionFixture, *identityProxy) func(*signin.SessionOptions) {
				return func(o *signin.SessionOptions) { o.Locker = unsupportedLocker{} }
			}, token)
		},
		"identity changed": func(t *testing.T) outcome {
			return sessionCase(t, func(f *sessionFixture, _ *identityProxy) func(*signin.SessionOptions) {
				f.identity.ClientID = "other"
				return nil
			}, token)
		},
		"the keychain refuses the renewed sign-in": func(t *testing.T) outcome {
			return sessionCase(t, func(f *sessionFixture, _ *identityProxy) func(*signin.SessionOptions) {
				f.kc.Fail("set", errors.New("User interaction is not allowed."))
				return nil
			}, token)
		},
		"the keychain cannot be read": func(t *testing.T) outcome {
			return sessionCase(t, func(f *sessionFixture, _ *identityProxy) func(*signin.SessionOptions) {
				f.kc.Fail("get", errors.New("locked"))
				return nil
			}, token)
		},
		"login: the exchange refused, quoting the request": func(t *testing.T) outcome {
			idp := newIDP(t)
			p := newIdentityProxy(t, idp)
			var form url.Values
			p.setToken(func(w http.ResponseWriter, r *http.Request, forward func() page) {
				form = r.PostForm
				echoSecrets(http.StatusBadRequest)(w, r, forward)
			})
			_, err := signin.Login(context.Background(), loginOptions(t, idp, newBrowser(), &listenRecorder{}, io.Discard))
			require.Error(t, err)
			state := idp.AuthorizeRequests()[0].Get("state")
			return outcome{err: err, secrets: map[string]string{"code": form.Get("code"), "verifier": form.Get("code_verifier"),
				"state": state}}
		},
		"login: the answer lost": func(t *testing.T) outcome {
			idp := newIDP(t)
			p := newIdentityProxy(t, idp)
			var form url.Values
			p.setToken(func(w http.ResponseWriter, r *http.Request, forward func() page) {
				form = r.PostForm
				dropAnswer(w, r, forward)
			})
			_, err := signin.Login(context.Background(), loginOptions(t, idp, newBrowser(), &listenRecorder{}, io.Discard))
			require.Error(t, err)
			return outcome{err: err, secrets: map[string]string{"code": form.Get("code"), "verifier": form.Get("code_verifier"),
				"access": idp.TokenRequests()[0].Get("code")}}
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			o := run(t)
			var texts []string
			if o.err != nil {
				texts = shown(o.err)
			}
			texts = append(texts, o.notices...)
			require.NotEmpty(t, texts, "nothing to check")
			for _, text := range texts {
				for what, secret := range o.secrets {
					assert.False(t, secret != "" && holdsPartOf(text, secret), "%s shows part of the %s", text, what)
				}
			}
		})
	}
}
