#!/bin/sh
# Install the lorvik CLI from a GitHub release.
#
#   sh install.sh [version]
#
# version is a release tag such as v0.3.0; default is the latest release.
# Environment:
#   LORVIK_INSTALL_DIR     target directory (default $HOME/.local/bin)
#   LORVIK_DOWNLOAD_BASE   directory or URL prefix holding the archive and
#                          checksums.txt, replacing the GitHub release URL.
#                          A network source must be https; plain http is
#                          accepted for localhost only, never through a
#                          proxy. Redirects may not leave https, and a
#                          localhost http source may not redirect at all.
#                          Without curl, wget downloads from https sources
#                          that do not redirect (GitHub does: install curl).
set -eu

REPO="BonfireTrunk/lorvik"

fail() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
linux | darwin) ;;
*) fail "unsupported OS: $os (linux and darwin only)" ;;
esac

case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) fail "unsupported architecture: $(uname -m) (amd64 and arm64 only)" ;;
esac

version=${1:-}
if [ -n "${LORVIK_DOWNLOAD_BASE:-}" ]; then
	base=${LORVIK_DOWNLOAD_BASE%/}
elif [ -n "$version" ]; then
	base="https://github.com/$REPO/releases/download/$version"
else
	base="https://github.com/$REPO/releases/latest/download"
fi

case "$base" in
http://*)
	authority=${base#http://}
	authority=${authority%%/*}
	case "$authority" in
	*@*) fail "refusing the download source: a user name or password in the URL" ;;
	esac
	case "$authority" in
	localhost | localhost:* | 127.0.0.1 | 127.0.0.1:* | '[::1]' | '[::1]:'*) ;;
	*) fail "refusing $base: plain http is allowed for localhost only; use https" ;;
	esac
	;;
esac

install_dir=${LORVIK_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}
asset="lorvik_${os}_${arch}.tar.gz"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

fetch() {
	case "$base" in
	file://*) cp "${base#file://}/$1" "$2" ;;
	https://*)
		if command -v curl >/dev/null 2>&1; then
			curl -fsSL --proto '=https' --proto-redir '=https' -o "$2" "$base/$1"
		elif command -v wget >/dev/null 2>&1; then
			# wget cannot refuse a redirect from https to http, so it follows none.
			wget -q --max-redirect=0 -O "$2" "$base/$1" ||
				fail "could not download $1 from the download source. Without curl this works only when the source does not redirect (GitHub does): install curl"
		else
			fail "curl is required for an https download"
		fi
		;;
	http://*)
		if command -v curl >/dev/null 2>&1; then
			curl -fsSL --noproxy '*' --proto '=http' --max-redirs 0 -o "$2" "$base/$1"
		elif command -v wget >/dev/null 2>&1; then
			wget -q --no-proxy --max-redirect=0 -O "$2" "$base/$1"
		else
			fail "curl or wget is required"
		fi
		;;
	*) cp "$base/$1" "$2" ;;
	esac
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	else
		fail "sha256sum or shasum is required to verify the download"
	fi
}

printf 'Downloading %s\n' "$asset" >&2
fetch "$asset" "$tmp/$asset" || fail "could not download $asset from the download source"
fetch checksums.txt "$tmp/checksums.txt" || fail "could not download checksums.txt from the download source"

# A record is "<64 hex>  <name>" or "<64 hex> *<name>"; the name is the whole
# rest of the line.
want=$(awk -v f="$asset" 'length($0) > 66 && substr($0, 1, 64) ~ /^[0-9a-fA-F]+$/ &&
	(substr($0, 65, 2) == "  " || substr($0, 65, 2) == " *") && substr($0, 67) == f { print tolower(substr($0, 1, 64)) }' "$tmp/checksums.txt")
[ -n "$want" ] || fail "$asset is not listed in checksums.txt"
[ "$(printf '%s\n' "$want" | wc -l)" -eq 1 ] || fail "$asset is listed more than once in checksums.txt"
got=$(sha256_of "$tmp/$asset")
[ "$want" = "$got" ] || fail "checksum mismatch for $asset: expected $want, got $got"

tar -xzf "$tmp/$asset" -C "$tmp" lorvik || fail "could not extract lorvik from $asset"
mkdir -p "$install_dir"
mv "$tmp/lorvik" "$install_dir/lorvik.new"
chmod 755 "$install_dir/lorvik.new"
mv "$install_dir/lorvik.new" "$install_dir/lorvik"

printf 'Installed %s\n' "$install_dir/lorvik"
"$install_dir/lorvik" version

case ":${PATH}:" in
*":$install_dir:"*) ;;
*) printf '\n%s is not on your PATH. Add it, for example:\n  export PATH="%s:$PATH"\n' "$install_dir" "$install_dir" >&2 ;;
esac
