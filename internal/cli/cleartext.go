package cli

import (
	"net/netip"
	"net/url"
	"strings"

	"github.com/BonfireTrunk/lorvik/internal/cli/cmdutil"
)

// refuseClearText stops a sign-in that would send a password or a GitHub
// token over plain http to a server that is not this machine. A private
// network address is refused too: shared Wi-Fi hands out the same 192.168 and
// 10 ranges as a home network, and the CLI cannot tell them apart. Storing a
// token you already hold (login --token) sends nothing by itself, so it is the
// way to use a server on a trusted private network that has no https, though
// the commands after it send the token unencrypted.
func refuseClearText(apiURL string) error {
	u, err := url.Parse(apiURL)
	switch {
	case err != nil:
		return nil //nolint:nilerr // client.New refuses an address that does not parse
	case !strings.EqualFold(u.Scheme, "http"), ownMachine(u.Hostname()):
		return nil
	}
	return cmdutil.Usagef("refusing to send your password or token to %s over plain http; anyone on the network path could read it\nhint: serve lorvik over https (a TLS reverse proxy in front of lorvikd) and use that address; on a private network you trust, `lorvik login --token <secret>` stores a token you already have and sends nothing itself, but every later command then sends that token unencrypted", apiURL)
}

// ownMachine reports whether host names this machine: localhost, a name under
// .localhost, or a loopback address.
func ownMachine(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}
