package auth

// Authenticator verifies a set of login credentials. The JWT service issues
// tokens once the credentials check out; it does not decide whether they are
// valid.
type Authenticator interface {
	Authenticate(username, password string) error
}

// AllowAll accepts every credential. It is the explicit debt placeholder:
// the panel currently trusts any non-empty username/password (the old
// TODO(auth) at the login handler). Swapping in an htpasswd, OIDC, or user
// table implementation is a one-line change at the composition root, and the
// type name makes the debt visible at that wiring site instead of hiding it
// behind a comment.
type AllowAll struct{}

// Authenticate always succeeds.
func (AllowAll) Authenticate(username, password string) error { return nil }
