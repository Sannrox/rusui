package env

import (
	"os"
	"path/filepath"
	"strings"
)

// FakeMachineBackend is a backend program for tests that implements the
// ADR 0094 D2 contract over a host directory: a machine is a directory,
// and exec runs argv on the host with the guest's /workspace, /run/rusui,
// network device list, boot id, and plane CA mapped under it. It never
// runs a command that otherwise names /proc, so a guest kill cannot reach
// host processes. Node in a guest reaches only loopback and sees no
// network interface, as in a machine without a network device. No
// hypervisor is needed.
type FakeMachineBackend struct {
	Dir  string
	Path string
}

// FakeMachineFaults break one ADR 0094 D4 property of every machine the
// fake creates afterwards, so the machine profile check's refusals run
// without a hypervisor.
type FakeMachineFaults struct {
	// NetDevice gives the guest eth0 and lets its node dial out.
	NetDevice bool
	// NoCA mounts no plane CA.
	NoCA bool
	// HostProc, when set, is a host process table directory each guest
	// process appears in, as a container's processes do on its host.
	HostProc string
	// FailStop makes stop fail.
	FailStop bool
}

// NewFakeMachineBackend writes the program into dir, which the test owns.
func NewFakeMachineBackend(dir string) (FakeMachineBackend, error) {
	f := FakeMachineBackend{Dir: dir, Path: filepath.Join(dir, "backend")}
	script := strings.ReplaceAll(fakeMachineScript, "@STATE@", dir)
	if err := os.WriteFile(filepath.Join(dir, "nonet.js"), []byte(fakeNoNetJS), 0o600); err != nil {
		return f, err
	}
	return f, os.WriteFile(f.Path, []byte(script), 0o700)
}

// SetFaults replaces the fake's faults.
func (f FakeMachineBackend) SetFaults(x FakeMachineFaults) error {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return ""
	}
	vars := "NETDEV='" + flag(x.NetDevice) + "'\nNOCA='" + flag(x.NoCA) + "'\nFAILSTOP='" + flag(x.FailStop) + "'\nHOSTPROC='" + x.HostProc + "'\n"
	return os.WriteFile(filepath.Join(f.Dir, "faults"), []byte(vars), 0o600)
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
NETDEV= NOCA= FAILSTOP= HOSTPROC=
[ -f "$S/faults" ] && . "$S/faults"
if [ "$op" = create ]; then
	spec=$(cat)
	{ rec create "$spec"; printf '\036'; } >> "$S/log"
	name=$(printf '%s' "$spec" | sed -n 's/^{"name":"\([^"]*\)".*/\1/p')
	[ -n "$name" ] || exit 1
	h="fake-$name"
	if [ ! -d "$S/m/$h" ]; then
		R="$S/m/$h/root"
		mkdir -p "$R/sys/class/net/lo" && echo running > "$S/m/$h/state" || exit 1
		[ -z "$NETDEV" ] || mkdir "$R/sys/class/net/eth0"
		od -An -tx1 -N16 /dev/urandom | tr -d ' \n' > "$R/boot_id"
		ca=$(printf '%s' "$spec" | sed -n 's/.*"ca_file":"\([^"]*\)".*/\1/p')
		[ -n "$NOCA" ] || [ ! -f "$ca" ] || cp "$ca" "$R/ca.crt" || exit 1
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
	[ -d "$d" ] && [ -z "$FAILSTOP" ] || exit 1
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
		a=$(printf '%sX' "$a" | sed "s#/workspace#$R/workspace#g; s#/run/rusui#$R/run/rusui#g; s#/sys/class/net#$R/sys/class/net#g; s#/proc/sys/kernel/random/boot_id#$R/boot_id#g; s#/usr/local/share/ca-certificates/rusui-plane.crt#$R/ca.crt#g")
		case $a in */proc/*) exit 0 ;; esac
		set -- "$@" "${a%X}"
		i=$((i + 1))
	done
	[ -n "$NETDEV" ] || export NODE_OPTIONS="--require=$S/nonet.js"
	[ -z "$HOSTPROC" ] || ln -s "/proc/$$" "$HOSTPROC/$$"
	exec "$@" ;;
*)
	exit 2 ;;
esac
`

// fakeNoNetJS confines node in a fake guest to loopback: a dial elsewhere
// fails as it does without a network device, and no interface but
// loopback is listed.
const fakeNoNetJS = `const net=require("net"),os=require("os");
const loop=h=>h==null||h===""||h==="localhost"||h==="::1"||/^127\./.test(h);
const connect=net.Socket.prototype.connect;
net.Socket.prototype.connect=function(...a){let o=Array.isArray(a[0])?a[0][0]:a[0];if(o===null||typeof o!=="object")o={host:typeof a[1]==="string"?a[1]:undefined};
if(!o.path&&!loop(o.host)){process.nextTick(()=>this.destroy(Object.assign(new Error("connect ENETUNREACH "+o.host),{code:"ENETUNREACH"})));return this;}
return connect.apply(this,a);};
const ifs=os.networkInterfaces;os.networkInterfaces=()=>Object.fromEntries(Object.entries(ifs()).filter(([,v])=>v.every(x=>x.internal)));
`
