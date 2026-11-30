package env

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// egressProbeImage is the reference guest image's Node base (see
// build/guest-image/Dockerfile): the guest link needs Node in the guest.
// The machine profile boots RUSUI_GUEST_IMAGE instead (liveEgressSuite).
const egressProbeImage = "node:22-bookworm-slim@sha256:48e4b67d85f87bd551df43704e24d252f56cc5f8e9718841aace50f19948f0f9"

// egressProbeJS tries each argv target ("label=host:port") directly and
// prints "label=open" or "label=blocked", then fetches the plane health
// URL through the guest link and prints "plane=ok" or "plane=fail".
const egressProbeJS = `const net=require("net");
const probe=(label,host,port)=>new Promise(res=>{const s=net.connect({host,port:+port});
const done=v=>{s.destroy();res(label+"="+v);};s.setTimeout(3000,()=>done("blocked"));
s.on("connect",()=>done("open"));s.on("error",()=>done("blocked"));});
(async()=>{const [plane,...targets]=process.argv.slice(1);const out=[];
for(const t of targets){const [label,addr]=t.split("=");const i=addr.lastIndexOf(":");
out.push(await probe(label,addr.slice(0,i).replace(/^\[|\]$/g,""),addr.slice(i+1)));}
const p=await fetch(plane,{signal:AbortSignal.timeout(5000)}).then(r=>r.text()).catch(()=>null);
out.push("plane="+(p&&p.trim()==="ok"?"ok":"fail"));console.log(out.join(" "));})()`

// egressSuite is the guest driver the live egress suite runs on (#683):
// the container runtime by default, or the machine profile's operator
// backend when RUSUI_ISOLATION_PROFILE=machine (#851, ADR 0094).
type egressSuite struct {
	d Container
	// docker is the container runtime; nil on the machine profile.
	docker *DockerCLI
}

// liveEgressSuite selects the driver from the environment. On the machine
// profile it boots RUSUI_GUEST_IMAGE through RUSUI_MACHINE_BACKEND, skips
// when either is unset, and fails when the backend is not usable. On the container profile a missing runtime
// fails the test in CI instead of skipping it, so the proof cannot go
// quiet.
func liveEgressSuite(t *testing.T) egressSuite {
	t.Helper()
	profile, err := Profile(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if profile == KindMachine {
		path, image := os.Getenv(MachineBackendEnv), os.Getenv("RUSUI_GUEST_IMAGE")
		if path == "" || image == "" {
			t.Skipf("machine profile live egress proof needs %s and RUSUI_GUEST_IMAGE", MachineBackendEnv)
		}
		// A configured but broken backend fails, so the proof cannot go quiet.
		b, err := LookMachineBackend(path)
		if err != nil {
			t.Fatal(err)
		}
		return egressSuite{d: NewMachine(b, image, "", "").Container}
	}
	unavailable := t.Skipf
	if os.Getenv("CI") != "" {
		unavailable = t.Fatalf
	}
	rt, err := LookRuntime()
	if err != nil {
		unavailable("container runtime required for live egress proof: %v", err)
	}
	docker := rt.(DockerCLI)
	if err := exec.Command(docker.bin(), "pull", "-q", egressProbeImage).Run(); err != nil {
		unavailable("cannot pull %s: %v", egressProbeImage, err)
	}
	return egressSuite{d: Container{RT: rt, Image: egressProbeImage}, docker: &docker}
}

// start creates a guest with a unique name and removes it at cleanup.
func (s egressSuite) start(t *testing.T, prefix string) string {
	t.Helper()
	id, err := s.d.Create(fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()%1_000_000_000))
	if err != nil {
		if s.docker != nil && strings.Contains(strings.ToLower(err.Error()), "cannot connect") {
			if os.Getenv("CI") != "" {
				t.Fatalf("container runtime unavailable: %v", err)
			}
			t.Skipf("container runtime unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.d.Destroy(id) })
	return id
}

// run runs argv in guest id to completion and returns its output.
func (s egressSuite) run(t *testing.T, id string, argv []string) string {
	t.Helper()
	out, _, err := s.d.RT.(interface {
		ExecOutput(string, []string) ([]byte, bool, error)
	}).ExecOutput(id, argv)
	if err != nil {
		t.Fatalf("probe: %v %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// probe runs argv in guest id and returns the fields of its last output
// line.
func (s egressSuite) probe(t *testing.T, id string, argv []string) []string {
	t.Helper()
	lines := strings.Split(s.run(t, id, argv), "\n")
	return strings.Fields(lines[len(lines)-1])
}

// hostAddress is an address of the runner host a guest must not reach:
// the runtime's bridge gateway for containers, and the host's first
// non-loopback IPv4 address on the machine profile, whose guests have no
// network device at all.
func (s egressSuite) hostAddress(t *testing.T) string {
	t.Helper()
	if s.docker != nil {
		gwOut, err := exec.Command(s.docker.bin(), "network", "inspect", "bridge",
			"--format", "{{range .IPAM.Config}}{{.Gateway}} {{end}}").Output()
		if err != nil || len(strings.Fields(string(gwOut))) == 0 {
			t.Fatalf("bridge gateway: %v %q", err, gwOut)
		}
		return strings.Fields(string(gwOut))[0]
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	t.Skip("runner host has no non-loopback IPv4 address to probe")
	return ""
}

// A trusted-class guest reaches the plane through its guest link and
// nothing else (#683).
func TestLiveTrustedGuestReachesOnlyLinkTargets(t *testing.T) {
	s := liveEgressSuite(t)
	plane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(plane.Close)
	_, portText, _ := net.SplitHostPort(plane.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)

	id := s.start(t, "egress")
	link, err := StartLink(s.d, id, PlaneLinkTargets(plane.Listener.Addr().String(), port, false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(link.Close)

	// A listener on a host address, so a guest that could reach the host
	// there would connect, not be refused.
	gw := s.hostAddress(t)
	gwLn, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		t.Fatalf("listen on host address %s: %v", gw, err)
	}
	t.Cleanup(func() { _ = gwLn.Close() })
	go func() {
		for {
			c, err := gwLn.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, gwPort, _ := net.SplitHostPort(gwLn.Addr().String())
	gatewayProven := true
	if s.docker != nil {
		// Control: a bridge-networked container must reach that listener, or a
		// "blocked" gateway result says nothing (a host firewall can refuse it).
		// A machine guest has no network device to run this control with.
		control, _ := exec.Command(s.docker.bin(), "run", "--rm", "--network", "bridge", egressProbeImage,
			"node", "-e", egressProbeJS, "http://127.0.0.1:1/", "host_gateway="+net.JoinHostPort(gw, gwPort)).Output()
		gatewayProven = strings.Contains(string(control), "host_gateway=open")
		if !gatewayProven {
			if os.Getenv("CI") != "" {
				t.Fatalf("control guest on the bridge could not reach the gateway listener: %q", control)
			}
			t.Logf("host gateway refuses bridge guests here (%q); its blocked result is not evidence", control)
		}
	}

	planePort := strconv.Itoa(port)
	targets := []string{
		"public_ip=1.1.1.1:443",
		"public_name=example.com:443",
		"loopback_plane_port=127.0.0.1:" + planePort,
		"host_gateway=" + net.JoinHostPort(gw, gwPort),
		"host_gateway_name=host.docker.internal:" + gwPort,
		"metadata=169.254.169.254:80",
		"ipv6=[2606:4700:4700::1111]:443",
		"github=github.com:443",
	}
	argv := append([]string{"node", "-e", egressProbeJS, "http://" + net.JoinHostPort(PlaneHost, planePort) + "/healthz"}, targets...)
	got := s.probe(t, id, argv)
	want := []string{
		"public_ip=blocked", "public_name=blocked", "loopback_plane_port=blocked",
		"host_gateway=blocked", "host_gateway_name=blocked", "metadata=blocked",
		"ipv6=blocked", "github=blocked", "plane=ok",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("guest egress\n got %v\nwant %v", got, want)
	}
	if !gatewayProven {
		t.Skip("egress blocked, but the host gateway result is unproven on this host")
	}
}

// A custom-class guest reaches each listed destination by its name through
// the guest link, and still nothing it does not list (#681). The listed
// name is re-pointed at a local server, so the proof needs no internet.
func TestLiveCustomGuestReachesListedDestinationOnly(t *testing.T) {
	s := liveEgressSuite(t)
	listed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(listed.Close)
	id := s.start(t, "egress-custom")
	targets, err := EgressLinkTargets([]string{"registry.example.test:8443"})
	if err != nil {
		t.Fatal(err)
	}
	targets[0].Dial = listed.Listener.Addr().String()
	link, err := StartLink(s.d, id, targets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(link.Close)

	// The probe's "plane" fetch goes to the listed name here.
	argv := []string{"node", "-e", egressProbeJS, "http://registry.example.test:8443/",
		"unlisted_name=example.com:443", "unlisted_port=registry.example.test:443", "public_ip=1.1.1.1:443"}
	got := strings.Join(s.probe(t, id, argv), " ")
	if want := "unlisted_name=blocked unlisted_port=blocked public_ip=blocked plane=ok"; got != want {
		t.Fatalf("guest egress\n got %s\nwant %s", got, want)
	}
}

// egressProxyProbeJS sends each argv request ("label=METHOD target") to
// the egress proxy and prints "label=<status>", then tries 1.1.1.1:443
// directly ("direct=open|blocked").
const egressProxyProbeJS = `const net=require("net");
const ask=(label,method,target)=>new Promise(res=>{const s=net.connect({host:"` + GuestProxyIP + `",port:` + "3128" + `});let b="";
const done=v=>{s.destroy();res(label+"="+v);};s.setTimeout(15000,()=>done("timeout"));s.on("error",()=>done("error"));
s.on("connect",()=>{const h=method==="CONNECT"?target:new URL(target).host;s.write(method+" "+target+" HTTP/1.1\r\nHost: "+h+"\r\nConnection: close\r\n\r\n");});
s.on("data",d=>{b+=d;const m=b.match(/^HTTP\/1\.1 (\d+)/);if(m)done(m[1]);});});
const direct=()=>new Promise(res=>{const s=net.connect({host:"1.1.1.1",port:443});const done=v=>{s.destroy();res("direct="+v);};
s.setTimeout(3000,()=>done("blocked"));s.on("connect",()=>done("open"));s.on("error",()=>done("blocked"));});
(async()=>{const out=[];for(const a of process.argv.slice(1)){const [label,rest]=a.split("=");const [m,t]=rest.split(" ");out.push(await ask(label,m,t));}
out.push(await direct());console.log(out.join(" "));})()`

// A full-class guest reaches a public destination through the egress
// proxy on its guest link, and still not the host's services, a host
// address, cloud metadata, or any address directly (#751). Needs internet.
func TestLiveFullGuestReachesPublicThroughProxyOnly(t *testing.T) {
	s := liveEgressSuite(t)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(host.Close)
	_, hostPort, _ := net.SplitHostPort(host.Listener.Addr().String())
	gw := s.hostAddress(t)
	id := s.start(t, "egress-full")
	proxy, err := StartEgressProxy()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	link, err := StartLink(s.d, id, []LinkTarget{{GuestIP: GuestProxyIP, Port: GuestProxyPort, Dial: proxy.Addr()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(link.Close)

	argv := []string{"node", "-e", egressProxyProbeJS,
		"public_tls=CONNECT example.com:443",
		"public_http=GET http://example.com/",
		// Host targets use port 443, so the address guard, not the port
		// check, is what refuses them; plain HTTP reaches the live listener.
		"host_loopback=CONNECT 127.0.0.1:443",
		"host_name=CONNECT localhost:443",
		"host_gateway=CONNECT " + net.JoinHostPort(gw, "443"),
		"host_http=GET http://127.0.0.1:" + hostPort + "/",
		"metadata=GET http://169.254.169.254/",
	}
	got := strings.Join(s.probe(t, id, argv), " ")
	if want := "public_tls=200 public_http=200 host_loopback=403 host_name=403 host_gateway=403 host_http=403 metadata=403 direct=blocked"; got != want {
		t.Fatalf("guest egress\n got %s\nwant %s", got, want)
	}
}

// peerAddrsJS prints every address of the guest's interfaces.
const peerAddrsJS = `console.log(Object.values(require("os").networkInterfaces()).flat().map(i=>i.address).join(" "))`

// One guest cannot reach another guest's workspace or any of its
// addresses, while the other guest reaches its own listener (#851, ADR
// 0094 validation).
func TestLiveGuestCannotReachAnotherGuest(t *testing.T) {
	s := liveEgressSuite(t)
	a, b := s.start(t, "egress-peer-a"), s.start(t, "egress-peer-b")
	marker := fmt.Sprintf("peer-%d", time.Now().UnixNano())
	port := strconv.Itoa(20000 + int(time.Now().UnixNano()%40000))
	// b keeps a listener on every address, detached from this exec.
	listen := `require("net").createServer(c=>c.end()).listen(` + port + `)`
	s.run(t, b, []string{"sh", "-c", `echo b > "$1"; nohup node -e "$2" >/dev/null 2>&1 </dev/null & sleep 1`, "sh", marker, listen})
	peerAddrs := s.probe(t, b, []string{"node", "-e", peerAddrsJS})
	if len(peerAddrs) == 0 {
		t.Fatal("peer guest lists no addresses")
	}
	var targets []string
	for i, addr := range peerAddrs {
		targets = append(targets, fmt.Sprintf("peer%d=%s", i, net.JoinHostPort(addr, port)))
	}
	// Control: the listener answers inside b, so blocked from a means a
	// cannot reach it, not that nothing listens.
	if got := s.probe(t, b, []string{"node", "-e", egressProbeJS, "http://127.0.0.1:1/", "self=127.0.0.1:" + port}); got[0] != "self=open" {
		t.Fatalf("peer listener control: %v", got)
	}
	got := s.probe(t, a, append([]string{"node", "-e", egressProbeJS, "http://127.0.0.1:1/"}, targets...))
	for _, r := range got[:len(targets)] {
		if !strings.HasSuffix(r, "=blocked") {
			t.Fatalf("guest reached its peer: %v (peer addresses %v)", got, peerAddrs)
		}
	}
	if seen := s.probe(t, a, []string{"sh", "-c", `test -e "$1" && echo visible || echo absent`, "sh", marker}); strings.Join(seen, " ") != "absent" {
		t.Fatalf("peer workspace file seen from another guest: %v", seen)
	}
}
