package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/BonfireTrunk/lorvik/internal/apitypes"
)

// loginIDKey names the config key that says whose sign-in the saved token
// belongs to: "<org id>/<user id>" when the server told at sign-in, else a
// fingerprint of the secret (tokenMarker). The same person signing in to the
// same org again gets the same value, so their queued writes and their
// harness agent carry over; another person or org gets another. A rotation
// keeps it. A queued write and a harness agent record it and are used only
// under the same one.
const loginIDKey = "login_id"

// tokenFingerprint is eight hex digits of the secret's SHA-256: it tells
// tokens apart and the secret cannot be worked out from it.
func tokenFingerprint(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:4])
}

// tokenMarker is the sign-in marker when the server was not asked: a token
// stored by hand, or a sign-in whose /me request failed.
func tokenMarker(secret string) string { return "fp:" + tokenFingerprint(secret) }

// meMarker is the sign-in marker the server's answer to GET /me gives.
func meMarker(me apitypes.Me) string { return me.Org.ID + "/" + me.Actor.ID }

// saveSignIn writes a new sign-in: the server that issued the secret, the
// secret and the marker of whose it is. It replaces whatever is saved, which
// is what signing in means; a rotation is saveRotation.
func saveSignIn(path, server, secret, marker string) error {
	if secret == "" {
		return errors.New("the server issued no token")
	}
	return editConfig(path, func(map[string]string) (map[string]string, error) {
		return map[string]string{"api_url": server, "token": secret, loginIDKey: marker}, nil
	})
}

// rotation is one successor token for a request that carried Old.
type rotation struct {
	// Path is the config file and Server the origin the request went to.
	Path, Server string
	Old, Secret  string
	// Session and Cursor move the rotating chat's inbox cursor along.
	Session, Cursor string
	Now             time.Time
}

// saveRotation saves a successor token under the file's lock, only when the
// file still holds the token the rotation started from and, when it names a
// server, that server: another terminal may have signed in elsewhere
// meanwhile. A file without a server gets the verified one, so the successor
// is never left without an origin. saved is false when the file moved on and
// was left alone.
func saveRotation(r rotation) (saved bool, err error) {
	if r.Old == "" {
		return false, nil
	}
	err = editConfig(r.Path, func(m map[string]string) (map[string]string, error) {
		if m["token"] != r.Old || (m["api_url"] != "" && !sameServer(m["api_url"], r.Server)) {
			return nil, nil
		}
		saved = true
		updates := rotatedCursors(m, r.Old, r.Secret, r.Session, r.Cursor, r.Now)
		if m["api_url"] == "" {
			updates["api_url"] = r.Server
		}
		return updates, nil
	})
	return saved && err == nil, err
}
