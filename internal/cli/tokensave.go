package cli

import (
	"crypto/rand"
	"time"
)

// loginIDKey names the config key that says which sign-in the saved token
// belongs to. Every sign-in that saves a different secret or server writes a
// new value; a rotation keeps it. A harness agent and a queued write record it,
// so that neither outlives the sign-in (account, org) they were made under.
const loginIDKey = "login_id"

// tokenWrite is one change of the token in a config file.
type tokenWrite struct {
	// Path is the config file and Server the origin the secret belongs to.
	Path, Server string
	// Secret is the new token. Replaces is the token it succeeds: empty for a
	// sign-in, which replaces whatever is saved, else the secret the request
	// that was rotated carried.
	Secret, Replaces string
	// Session and Cursor move the rotating chat's inbox cursor along with a
	// rotation.
	Session, Cursor string
	Now             time.Time
}

// saveToken is the one place that saves a token. Under the file's lock it
// writes a sign-in as it is, and a rotation only when the file still holds the
// server and the token the rotation started from: another terminal may have
// signed in to another server or org meanwhile, and a successor of the old
// credential would then sit beside the new one's URL. saved is false when a
// rotation found the file changed and left it alone.
func saveToken(w tokenWrite) (saved bool, err error) {
	err = editConfig(w.Path, func(m map[string]string) (map[string]string, error) {
		if w.Replaces != "" {
			if m["token"] != w.Replaces || (m["api_url"] != "" && !sameServer(m["api_url"], w.Server)) {
				return nil, nil
			}
			saved = true
			return rotatedCursors(m, w.Replaces, w.Secret, w.Session, w.Cursor, w.Now), nil
		}
		saved = true
		updates := map[string]string{"api_url": w.Server, "token": w.Secret}
		if m["token"] != w.Secret || !sameServer(m["api_url"], w.Server) {
			updates[loginIDKey] = rand.Text()
		}
		return updates, nil
	})
	return saved && err == nil, err
}
