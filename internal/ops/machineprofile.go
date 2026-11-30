package ops

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sannrox/rusui/internal/env"
)

// MachineProfileName is the check that verifies the machine isolation
// profile on this host (ADR 0094 D4).
const MachineProfileName = "machine_profile"

// machineProbeLimit bounds each guest probe and each wait on a guest.
// Lifecycle operations are bounded by the backend's own timeout.
const machineProbeLimit = 30 * time.Second

// Direct addresses a guest must not reach: a public address and cloud
// metadata. The host's own addresses and the other guest are added per run.
var machineDirectDials = []string{"1.1.1.1:443", "169.254.169.254:80"}

// machineHolderJS is the long-lived guest process of one throwaway
// environment. A fixed shell reads the marker from exec's stdin and execs
// node with it as an argument, so the marker names the guest process and
// is on no host command line. It listens on every guest address so the
// other environment can try to reach it, prints the port and the guest's
// non-loopback addresses, and exits when stdin closes.
const machineHolderJS = `const net=require("net"),os=require("os");const s=net.createServer(c=>c.end());
s.listen(0,"0.0.0.0",()=>{const a=[];for(const v of Object.values(os.networkInterfaces()))for(const x of v)if(!x.internal&&x.family==="IPv4")a.push(x.address);console.log(JSON.stringify({port:s.address().port,addrs:a}));});
process.stdin.on("end",()=>process.exit(0));process.stdin.resume();`

// machineProbeJS reads the guest's network devices and boot id, fetches the
// plane health endpoint over the guest link with TLS verified against the
// mounted CA only, and tries each direct dial. A refused dial still crossed
// a network, so it counts as reached.
const machineProbeJS = `const fs=require("fs"),net=require("net"),https=require("https");const C=JSON.parse(process.argv[1]);const R={dials:{}};
try{R.net=fs.readdirSync("/sys/class/net").sort();}catch(e){R.net=null;}
try{R.boot=fs.readFileSync("/proc/sys/kernel/random/boot_id","utf8").trim();}catch(e){R.boot="";}
let ca=null;try{ca=fs.readFileSync(C.ca);}catch(e){}R.ca=ca!==null;
const plane=()=>new Promise(res=>{if(!ca)return res("no plane CA");const q=https.get({host:C.ip,port:C.port,servername:C.name,ca,path:"/healthz",headers:{host:C.name+":"+C.port},timeout:10000},r=>{let b="";r.setEncoding("utf8");r.on("data",d=>b+=d);r.on("end",()=>res(r.statusCode===200&&b.trim()==="ok"?"ok":"status "+r.statusCode));});q.on("timeout",()=>q.destroy(new Error("timeout")));q.on("error",e=>res(e.code||e.message));});
const dial=t=>new Promise(res=>{const i=t.lastIndexOf(":");const s=net.connect({host:t.slice(0,i),port:+t.slice(i+1),timeout:3000});const f=v=>{s.destroy();res(v);};s.on("connect",()=>f("open"));s.on("timeout",()=>f("blocked"));s.on("error",e=>f(e.code==="ECONNREFUSED"?"open":"blocked"));});
(async()=>{R.plane=await plane();await Promise.all(C.dials.map(async t=>{R.dials[t]=await dial(t);}));console.log(JSON.stringify(R));})();`

// MachineProbe is one run of the machine profile check.
type MachineProbe struct {
	Driver env.Machine
	// PlaneURL is the plane base URL whose /healthz the guests fetch.
	PlaneURL string
	// HostProc is the runner host's process table. Empty is /proc.
	HostProc string
}

type machineHolder struct {
	Port  int      `json:"port"`
	Addrs []string `json:"addrs"`
}

type machineProbeResult struct {
	Net   []string          `json:"net"`
	Boot  string            `json:"boot"`
	CA    bool              `json:"ca"`
	Plane string            `json:"plane"`
	Dials map[string]string `json:"dials"`
}

// errMachine is a D4 property the backend's machines do not have: the
// check is misconfigured, not merely unavailable.
type errMachine string

func (e errMachine) Error() string { return string(e) }

// CheckMachineProfile creates two throwaway environments through the
// backend and is ready only when both have every ADR 0094 D4 property.
// Both are removed whether it passes or fails. It boots machines, so it
// runs from `rusui diagnose` and from the plane's background verifier,
// never per /readyz request.
func CheckMachineProfile(p MachineProbe) Check {
	b, _ := p.Driver.RT.(env.MachineBackend)
	c := Check{Name: MachineProfileName, Blocker: true, Backend: b.Path}
	digest, err := fileDigest(b.Path)
	if err != nil {
		c.Status, c.Detail = StatusMisconfigured, "machine backend unreadable"
		return c
	}
	c.Digest = digest
	if err := p.run(); err != nil {
		c.Status, c.Detail = StatusUnavailable, err.Error()
		if _, ok := errors.AsType[errMachine](err); ok {
			c.Status = StatusMisconfigured
		}
		return c
	}
	c.Status = StatusReady
	c.Detail = "two machines: no network but loopback, plane reached over TLS with the mounted CA, own kernels, lifecycle repeatable"
	return c
}

func (p MachineProbe) run() error {
	u, err := url.Parse(p.PlaneURL)
	if err != nil || u.Scheme != "https" || u.Port() == "" {
		return errMachine("plane URL must be https with an explicit port")
	}
	port, _ := strconv.Atoi(u.Port())
	proc := p.HostProc
	if proc == "" {
		proc = "/proc"
	}
	var id [4]byte
	_, _ = rand.Read(id[:])
	base := "diagnose-machine-" + hex.EncodeToString(id[:])
	var handles []string
	defer func() {
		for _, h := range handles {
			_ = p.Driver.Destroy(h)
		}
	}()
	for _, n := range []string{"-a", "-b"} {
		h, err := p.Driver.CreateSpec(env.Spec{Name: base + n})
		if err != nil {
			return fmt.Errorf("cannot create a machine through the backend: %w", err)
		}
		handles = append(handles, h)
	}

	markers := make([]string, len(handles))
	holders := make([]machineHolder, len(handles))
	var release []func()
	releaseAll := func() {
		for _, stop := range release {
			stop()
		}
		release = nil
	}
	defer releaseAll()
	for i, h := range handles {
		var m [16]byte
		_, _ = rand.Read(m[:])
		markers[i] = "rusui-marker-" + hex.EncodeToString(m[:])
		stop, held, err := p.hold(h, markers[i])
		if err != nil {
			return err
		}
		release = append(release, stop)
		holders[i] = held
	}
	if err := checkHostProc(proc, markers); err != nil {
		return err
	}

	hostBoot, err := os.ReadFile(filepath.Join(proc, "sys/kernel/random/boot_id"))
	if err != nil {
		return fmt.Errorf("cannot read the host boot id")
	}
	boots := []string{strings.TrimSpace(string(hostBoot))}
	for i, h := range handles {
		other := holders[1-i]
		dials := slices.Clone(machineDirectDials)
		for _, a := range hostAddrs(proc) {
			dials = append(dials, net.JoinHostPort(a, u.Port()))
		}
		for _, a := range other.Addrs {
			dials = append(dials, net.JoinHostPort(a, strconv.Itoa(other.Port)))
		}
		res, err := p.probe(h, u.Host, port, dials)
		if err != nil {
			return err
		}
		if len(res.Net) != 1 || res.Net[0] != "lo" {
			return errMachine(fmt.Sprintf("guest has a network device: /sys/class/net lists %v", res.Net))
		}
		if !res.CA {
			return errMachine("plane CA is missing in the guest")
		}
		if res.Plane != "ok" {
			return fmt.Errorf("guest could not fetch the plane health endpoint over the link with TLS (%s)", res.Plane)
		}
		for _, d := range dials {
			if res.Dials[d] != "blocked" {
				return errMachine("guest reached " + d + " directly")
			}
		}
		if res.Boot == "" || slices.Contains(boots, res.Boot) {
			return errMachine("guest boot id is not its own: it equals the host's or the other guest's")
		}
		boots = append(boots, res.Boot)
	}
	releaseAll()

	for _, h := range handles {
		if err := p.lifecycle(h); err != nil {
			return err
		}
	}
	for range 2 {
		for _, h := range handles {
			if err := p.Driver.Destroy(h); err != nil {
				return fmt.Errorf("remove failed: %w", err)
			}
		}
	}
	handles = nil
	return nil
}

// hold starts the marker process in handle and reads its listener.
func (p MachineProbe) hold(handle, marker string) (func(), machineHolder, error) {
	argv := []string{"/bin/sh", "-c", `read -r m && exec node -e "$0" "$m"`, machineHolderJS}
	stdin, stdout, stop, err := p.Driver.ExecStdio(handle, argv, nil)
	if err != nil {
		return nil, machineHolder{}, fmt.Errorf("cannot exec in the guest: %w", err)
	}
	var held machineHolder
	line, err := within(stop, func() ([]byte, error) {
		if _, err := io.WriteString(stdin, marker+"\n"); err != nil {
			return nil, err
		}
		return bufio.NewReader(stdout).ReadBytes('\n')
	})
	if err != nil || json.Unmarshal(line, &held) != nil {
		stop()
		return nil, held, fmt.Errorf("guest marker process did not start")
	}
	return func() { _ = stdin.Close(); stop() }, held, nil
}

// probe runs machineProbeJS in handle over a guest link to the plane.
func (p MachineProbe) probe(handle, planeDial string, port int, dials []string) (machineProbeResult, error) {
	var res machineProbeResult
	link, err := env.StartLink(p.Driver, handle, env.PlaneLinkTargets(planeDial, port, false))
	if err != nil {
		return res, fmt.Errorf("guest link did not start: %w", err)
	}
	defer link.Close()
	arg, _ := json.Marshal(map[string]any{"ip": env.GuestPlaneIP, "port": port, "name": env.PlaneHost, "ca": env.GuestCAPath, "dials": dials})
	stdin, stdout, stop, err := p.Driver.ExecStdio(handle, []string{"node", "-e", machineProbeJS, string(arg)}, nil)
	if err != nil {
		return res, fmt.Errorf("cannot exec in the guest: %w", err)
	}
	defer stop()
	_ = stdin.Close()
	out, err := within(stop, func() ([]byte, error) { return io.ReadAll(io.LimitReader(stdout, 64<<10)) })
	// The verdict is the last line; node may warn before it.
	out = bytes.TrimSpace(out)
	if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
		out = out[i+1:]
	}
	if err != nil || json.Unmarshal(out, &res) != nil {
		return res, fmt.Errorf("guest probe failed")
	}
	return res, nil
}

// lifecycle stops and starts handle twice each and checks that a file
// written before the stop survives (ADR 0094 D4, D5).
func (p MachineProbe) lifecycle(handle string) error {
	const probeFile = ".rusui-machine-probe"
	if err := p.Driver.RT.Exec(handle, []string{"/bin/sh", "-c", "echo kept > " + probeFile}); err != nil {
		return fmt.Errorf("cannot write a file in the guest: %w", err)
	}
	for _, op := range []struct {
		name string
		do   func(string) error
	}{{"stop", p.Driver.Sleep}, {"stop", p.Driver.Sleep}, {"start", p.Driver.Wake}, {"start", p.Driver.Wake}} {
		if err := op.do(handle); err != nil {
			return fmt.Errorf("%s failed: %w", op.name, err)
		}
	}
	if !p.Driver.RT.HasFile(handle, probeFile) {
		return errMachine("start lost a file written before stop")
	}
	return nil
}

// within runs read and gives up after machineProbeLimit, ending the guest
// command with stop so read returns.
func within(stop func(), read func() ([]byte, error)) ([]byte, error) {
	t := time.AfterFunc(machineProbeLimit, stop)
	defer t.Stop()
	return read()
}

// checkHostProc fails when a marker is in the host's process table, or
// when the table could hide one: an absence counts only once PID 1 and a
// process of another user are readable.
func checkHostProc(proc string, markers []string) error {
	if b, err := os.ReadFile(filepath.Join(proc, "1", "cmdline")); err != nil || len(b) == 0 {
		return errMachine("host /proc hides PID 1: a guest process could be hidden too")
	}
	ents, err := os.ReadDir(proc)
	if err != nil {
		return fmt.Errorf("cannot read the host process table")
	}
	self := strconv.Itoa(os.Getuid())
	other := false
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		cmd, err := os.ReadFile(filepath.Join(proc, e.Name(), "cmdline"))
		if err != nil || len(cmd) == 0 {
			continue
		}
		for _, m := range markers {
			if bytes.Contains(cmd, []byte(m)) {
				return errMachine("a guest process is visible on the host: the guest shares the host kernel")
			}
		}
		if uid := procUID(filepath.Join(proc, e.Name(), "status")); uid != "" && uid != self {
			other = true
		}
	}
	if !other {
		return errMachine("host /proc hides other users' processes: a guest process could be hidden too")
	}
	return nil
}

func procUID(status string) string {
	b, err := os.ReadFile(status)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(b)) {
		if rest, ok := strings.CutPrefix(line, "Uid:"); ok {
			if f := strings.Fields(rest); len(f) > 0 {
				return f[0]
			}
		}
	}
	return ""
}

// hostAddrs are the runner host's IPv4 interface addresses and default
// gateway, which a guest must not reach directly.
func hostAddrs(proc string) []string {
	var out []string
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
				out = append(out, n.IP.String())
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(proc, "net/route")); err == nil {
		for line := range strings.Lines(string(b)) {
			// Iface Destination Gateway ...: the default route has
			// destination 00000000; addresses are little-endian hex.
			f := strings.Fields(line)
			if len(f) < 3 || f[1] != "00000000" {
				continue
			}
			if gw, err := strconv.ParseUint(f[2], 16, 32); err == nil && gw != 0 {
				ip := make(net.IP, 4)
				binary.LittleEndian.PutUint32(ip, uint32(gw))
				out = append(out, ip.String())
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// MachineProfile is this runner's latest machine_profile result, read by
// GET /readyz and the public-repository fence (ADR 0094 D4, D7). It is not
// ready until a run passes.
type MachineProfile struct {
	mu    sync.Mutex
	check Check
}

// NewMachineProfile is a result that is not ready yet: a run is pending,
// or reason names why none can run.
func NewMachineProfile(backend, reason string) *MachineProfile {
	c := Check{Name: MachineProfileName, Blocker: true, Status: StatusUnavailable, Detail: "machine profile check has not passed yet", Backend: backend}
	if reason != "" {
		c.Status, c.Detail = StatusMisconfigured, reason
	}
	return &MachineProfile{check: c}
}

// Check is the latest result.
func (m *MachineProfile) Check() Check {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.check
}

// Record replaces the latest result.
func (m *MachineProfile) Record(c Check) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.check = c
}

// Refusal is why public-repository work may not start, or "" when the
// check has passed.
func (m *MachineProfile) Refusal() string {
	c := m.Check()
	if c.Status == StatusReady {
		return ""
	}
	return "machine profile not verified: " + c.Detail
}

// Run verifies p until a run passes, waiting retry between runs. A
// passing result stays: the runner's profile and backend change only
// across a restart (ADR 0094 D6).
func (m *MachineProfile) Run(p MachineProbe, retry time.Duration) {
	for {
		c := CheckMachineProfile(p)
		m.Record(c)
		if c.Status == StatusReady {
			return
		}
		time.Sleep(retry)
	}
}
