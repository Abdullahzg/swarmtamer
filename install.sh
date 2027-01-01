#!/bin/sh
# Installs swarmtamer for the current user. No root needed.
#
#   curl -fsSL https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.sh | sh
#
# From a folder of release files instead of the internet:
#
#   sh install.sh --from-dir ./dist
#
# Options:
#   --from-dir DIR      folder holding the release archive and checksums.txt
#   --install-dir DIR   where the program goes (default: ~/.local/bin)
#   --no-path           do not add the folder to PATH in your shell profile
#   --no-setup          do not run "swarmtamer setup" afterwards
#   --yes               let setup apply its changes without asking
#   --every-chat        also tell every chat that swarmtamer is here, so your
#                       agent asks before a swarm whether to use it
set -eu

NAME=swarmtamer
ALIAS=swt
REPO=Abdullahzg/swarmtamer

from_dir=""
install_dir="${HOME}/.local/bin"
no_path=0
no_setup=0
yes=0
every=""

die() {
	echo "$NAME install: $*" >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case "$1" in
	--from-dir) [ $# -ge 2 ] || die "--from-dir needs a folder"; from_dir="$2"; shift 2 ;;
	--from-dir=*) from_dir="${1#*=}"; shift ;;
	--install-dir) [ $# -ge 2 ] || die "--install-dir needs a folder"; install_dir="$2"; shift 2 ;;
	--install-dir=*) install_dir="${1#*=}"; shift ;;
	--no-path) no_path=1; shift ;;
	--no-setup) no_setup=1; shift ;;
	--yes) yes=1; shift ;;
	--every-chat) every="--every-chat"; shift ;;
	-h | --help) sed -n '2,18p' "$0" 2>/dev/null | sed 's/^# \{0,1\}//'; exit 0 ;;
	*) die "unknown option $1" ;;
	esac
done

# The platform. (The two variables are for the tests, which check this script
# on a machine it is not meant for.)
os="${SWARMTAMER_INSTALL_OS:-$(uname -s)}"
case "$os" in
Linux | linux) os=linux ;;
Darwin | darwin) os=darwin ;;
*) die "this script is for Linux and macOS. On Windows use install.ps1." ;;
esac
arch="${SWARMTAMER_INSTALL_ARCH:-$(uname -m)}"
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "there is no build for this processor ($arch)." ;;
esac

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		die "neither sha256sum nor shasum is available, so the download cannot be checked."
	fi
}

fetch() { # fetch URL FILE
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$1" -o "$2"
	elif command -v wget >/dev/null 2>&1; then
		wget -q "$1" -O "$2"
	else
		die "neither curl nor wget is available."
	fi
}

work="$(mktemp -d 2>/dev/null || mktemp -d -t "$NAME")"
trap 'rm -rf "$work"' EXIT INT TERM

# 1. The checksums, then the archive they name.
if [ -n "$from_dir" ]; then
	[ -f "$from_dir/checksums.txt" ] || die "no checksums.txt in $from_dir."
	cp "$from_dir/checksums.txt" "$work/checksums.txt"
else
	base="https://github.com/$REPO/releases/latest/download"
	echo "Downloading $NAME from github.com/$REPO ..."
	fetch "$base/checksums.txt" "$work/checksums.txt"
fi
line="$(tr -d '\r' <"$work/checksums.txt" | grep -E "^[0-9a-fA-F]{64}  ?\*?${NAME}_[^ ]+_${os}_${arch}\.tar\.gz\$" | head -n 1 || true)"
[ -n "$line" ] || die "the release has no $os $arch build listed in checksums.txt."
want="$(echo "$line" | cut -d' ' -f1 | tr 'A-F' 'a-f')"
file="$(echo "$line" | sed -E 's/^[0-9a-fA-F]{64}  ?\*?//')"
if [ -n "$from_dir" ]; then
	[ -f "$from_dir/$file" ] || die "$file is listed in checksums.txt but is not in $from_dir."
	cp "$from_dir/$file" "$work/$file"
else
	fetch "$base/$file" "$work/$file"
fi

# 2. Nothing is unpacked or run before the checksum matches.
got="$(sha256 "$work/$file")"
if [ "$got" != "$want" ]; then
	echo "$NAME install: $file does not match its published checksum. Nothing was installed." >&2
	echo "  expected $want" >&2
	echo "  got      $got" >&2
	exit 1
fi
echo "Checksum OK: $file"

# 3. Unpack and put the program in place. The new file is moved over the old
#    one in a single step, so a copy that is running is not disturbed; a
#    governor of the old version hands over to the new one by itself.
mkdir -p "$work/x"
tar -xzf "$work/$file" -C "$work/x"
[ -f "$work/x/$NAME" ] || die "the archive does not contain $NAME."
mkdir -p "$install_dir"
cp "$work/x/$NAME" "$install_dir/.$NAME.new"
chmod 0755 "$install_dir/.$NAME.new"
mv -f "$install_dir/.$NAME.new" "$install_dir/$NAME"
ln -sf "$NAME" "$install_dir/$ALIAS"
echo "Installed $("$install_dir/$NAME" version 2>/dev/null || echo "$NAME") in $install_dir"

# 4. PATH: one marked line in your shell profile, only if it is needed.
case ":${PATH}:" in
*":$install_dir:"*) on_path=1 ;;
*) on_path=0 ;;
esac
if [ "$no_path" -eq 1 ]; then
	echo "PATH was not changed. The program is $install_dir/$NAME"
elif [ "$on_path" -eq 1 ]; then
	echo "$install_dir is already on your PATH."
else
	case "${SHELL:-}" in
	*/zsh) profile="$HOME/.zshrc" ;;
	*/bash) profile="$HOME/.bashrc" ;;
	*) profile="$HOME/.profile" ;;
	esac
	entry="export PATH=\"$install_dir:\$PATH\" # added by $NAME install"
	if [ -f "$profile" ] && grep -F "$entry" "$profile" >/dev/null 2>&1; then
		echo "$profile already adds $install_dir to your PATH. Open a new terminal to use '$NAME' by name."
	else
		printf '\n%s\n' "$entry" >>"$profile"
		echo "Added $install_dir to your PATH in $profile. Open a new terminal to use '$NAME' by name."
	fi
fi

# 5. Connect it to your agent tools. Setup shows every change first. When
#    this script is piped into sh, the questions are asked on the terminal.
if [ "$no_setup" -eq 1 ]; then
	echo "Next: $NAME setup"
elif [ "$yes" -eq 1 ]; then
	echo
	"$install_dir/$NAME" setup --yes $every || echo "Setup did not finish. Run it again any time: $NAME setup"
elif [ -t 0 ]; then
	echo
	"$install_dir/$NAME" setup $every || echo "Setup did not finish. Run it again any time: $NAME setup"
elif (exec </dev/tty) 2>/dev/null; then
	echo
	"$install_dir/$NAME" setup $every </dev/tty || echo "Setup did not finish. Run it again any time: $NAME setup"
else
	echo "Next: $NAME setup"
fi

echo
echo "Watch your agents:  $NAME top"
echo "See it work:        $NAME demo"
echo "Remove it again:    $NAME uninstall, then delete $install_dir/$NAME and $install_dir/$ALIAS"
