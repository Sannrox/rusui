package env

import (
	"os"
	"path/filepath"
	"strings"
)

// FakeMachineBackend is a backend program for tests that implements the
// ADR 0094 D2 contract over a host directory: a machine is a directory,
// and exec runs argv on the host with the guest's /workspace and
// /run/rusui mapped under it. It never runs a command that names /proc,
// so a guest kill cannot reach host processes. No hypervisor is needed.
type FakeMachineBackend struct {
	Dir  string
	Path string
}

// NewFakeMachineBackend writes the program into dir, which the test owns.
func NewFakeMachineBackend(dir string) (FakeMachineBackend, error) {
	f := FakeMachineBackend{Dir: dir, Path: filepath.Join(dir, "backend")}
	script := strings.ReplaceAll(fakeMachineScript, "@STATE@", dir)
	return f, os.WriteFile(f.Path, []byte(script), 0o700)
}

// Calls are the operations the backend received, in order: the operation,
// then its arguments, and for create the spec JSON it read.
func (f FakeMachineBackend) Calls() [][]string {
	b, _ := os.ReadFile(filepath.Join(f.Dir, "log"))
	var out [][]string
	for rec := range strings.SplitSeq(string(b), "\x1e") {
		if rec != "" {
			out = append(out, strings.Split(strings.TrimSuffix(rec, "\x1f"), "\x1f"))
		}
	}
	return out
}

// Root is the host directory standing in for the guest's root of handle.
func (f FakeMachineBackend) Root(handle string) string {
	return filepath.Join(f.Dir, "m", handle, "root")
}

const fakeMachineScript = `#!/bin/sh
S='@STATE@'
op=$1
shift
rec() { for a in "$@"; do printf '%s\037' "$a"; done; }
if [ "$op" = create ]; then
	spec=$(cat)
	{ rec create "$spec"; printf '\036'; } >> "$S/log"
	name=$(printf '%s' "$spec" | sed -n 's/^{"name":"\([^"]*\)".*/\1/p')
	[ -n "$name" ] || exit 1
	h="fake-$name"
	if [ ! -d "$S/m/$h" ]; then
		mkdir -p "$S/m/$h/root" && echo running > "$S/m/$h/state" || exit 1
	fi
	echo "$h"
	exit 0
fi
{ rec "$op" "$@"; printf '\036'; } >> "$S/log"
h=$1
shift
case $h in fake-*) ;; *) exit 3 ;; esac
d="$S/m/$h"
case $op in
stop)
	[ -d "$d" ] || exit 1
	echo stopped > "$d/state" ;;
start)
	[ -d "$d" ] || exit 1
	echo running > "$d/state" ;;
remove)
	rm -rf "$d" ;;
exec)
	[ "$(cat "$d/state" 2>/dev/null)" = running ] || exit 125
	R="$d/root"
	eval "$(env | sed -n 's/^RUSUI_GUEST_ENV_\([A-Za-z_][A-Za-z0-9_]*\)=.*/export \1="${RUSUI_GUEST_ENV_\1}"/p')"
	n=$#
	i=0
	while [ $i -lt $n ]; do
		a=$1
		shift
		case $a in */proc/*) exit 0 ;; esac
		a=$(printf '%sX' "$a" | sed "s#/workspace#$R/workspace#g; s#/run/rusui#$R/run/rusui#g")
		set -- "$@" "${a%X}"
		i=$((i + 1))
	done
	exec "$@" ;;
*)
	exit 2 ;;
esac
`
