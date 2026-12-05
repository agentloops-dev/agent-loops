// Package browser is the machine's browser (#3533, spike #3527): one Chromium per
// machine, which agentsd downloads on first use, starts with a kept profile,
// listening on 127.0.0.1 only, and stops when nobody has used it for a while. Agents drive
// it through Playwright (#3534, agentsd's browsertools.go); clients watch it by a screencast
// (screencast.go, #3528).
//
// On macOS, Chromium has a window for local takeover (#7259). Other hosts run it headless.
// The pinned Playwright toolset installs its matching Chromium build (Chrome for Testing).
// chromedp starts it and speaks CDP.
package browser

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

// Resource is the lease that one agent at a time holds while it drives the browser.
const Resource = "browser:agents"

// DisplayName is how the lease and the app's words name it.
const DisplayName = "This machine's browser"

// IdleAfter is how long the browser runs with no use and no lease before it stops.
const IdleAfter = 15 * time.Minute

// Toolset is Node and the pinned @playwright/mcp, installed: Node's binary and the
// node_modules folder that holds @playwright/mcp and playwright-core.
type Toolset struct {
	Node     string
	Packages string
}

// CLI is playwright-core's command line in the toolset.
func (t Toolset) CLI() string { return filepath.Join(t.Packages, "playwright-core", "cli.js") }

// MCP is @playwright/mcp's command line in the toolset, which agentsd starts per session.
func (t Toolset) MCP() string { return filepath.Join(t.Packages, "@playwright", "mcp", "cli.js") }

// Machine is this machine's browser. Make one with New; it starts nothing until Endpoint.
type Machine struct {
	// Binaries is where Playwright puts Chromium (PLAYWRIGHT_BROWSERS_PATH): in the
	// cache, as it can be downloaded again.
	Binaries string
	// Profile holds the sign-ins that agents on this machine share.
	Profile string
	// Install puts Node and the pinned packages on this machine, or says why it cannot.
	Install func(progress func(string)) (Toolset, error)
	// Busy is whether an agent holds or waits for the lease: the browser is not idle then.
	Busy func() bool
	// Env is the environment Node and Chromium run with.
	Env func() []string
	// Filter is what every browser tool's result goes through (#3534): the values filled
	// into its pages come out, and its images are masked.
	Filter Filter
	// Changed hears that Chromium started (true) or stopped (false), with its address, off
	// the machine's lock: the clients that watch the page are told (#3528). Each call runs
	// on its own goroutine, so a restart's stop can be heard after its start (#5196).
	Changed func(running bool, endpoint string)

	// launch starts Chromium as how says, and says how to reach it; a test gives its own.
	launch func(exe, profile string, env []string, how mode) (*process, error)
	// locate is the Chromium that the toolset installed; a test gives its own.
	locate func(t Toolset, env []string) (string, error)
	// localWindow starts Chromium with a window on macOS.
	localWindow bool

	mu      sync.Mutex
	running *process
	// webauthn is whether the next start has WebAuthn (Passkeys): until the browser stops.
	webauthn bool
	toolset  Toolset
	lastUsed time.Time
	stopLoop chan struct{}
	loopDone chan struct{}
	stopped  bool
	// woken is when a sweep last started the browser (Sweep).
	woken time.Time
	// sitesMu guards the files of the sites' last uses, and each process's visits (bounds.go).
	// It is taken after mu and never before it.
	sitesMu sync.Mutex
}

// process is a running Chromium.
type process struct {
	endpoint string
	pid      int
	done     <-chan struct{}
	stop     func()
	// webauthn is whether its pages have WebAuthn, for a software passkey (#4085).
	webauthn bool
	// store is its cookies, for Settings ▸ Browser (sites.go).
	store cookieStore
	// below is whether the window keeper runs and local takeover can show a window.
	below bool
	// shown is how many hand-offs have its window on the screen now (ShowWindow), under
	// the machine's lock: the keeper moves nothing then.
	shown int
	// parking is held by the keeper for one look at the windows, and by ShowWindow while it
	// counts the window shown, so a look that started before a hand-off cannot move its
	// window back below the screen (#8482).
	parking sync.Mutex
	// watch hears the address of each page it opens, until it ends; visits is those sites since
	// the last sweep, under sitesMu, and swept when that was (bounds.go).
	watch  func(opened func(string))
	visits siteUses
	swept  time.Time
}

type mode struct{ headed, webauthn bool }

// New is the machine's browser with its binaries under cache and its profile under root.
func New(cache, root string, install func(func(string)) (Toolset, error), busy func() bool, env func() []string) *Machine {
	return &Machine{
		Binaries:    filepath.Join(cache, "browser", "chromium"),
		Profile:     filepath.Join(root, "browser", "profile"),
		Install:     install,
		Busy:        busy,
		Env:         env,
		launch:      launchChromium,
		locate:      locateChromium,
		localWindow: runtime.GOOS == "darwin",
	}
}

// Connection identifies one browser process. Exited closes when the process exits.
type Connection struct {
	Endpoint string
	Exited   <-chan struct{}
}

// Lost reports whether the process has exited.
func (c Connection) Lost() bool { return processExited(c.Exited) }

func processExited(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// ErrLost means the caller must see the exit before starting a replacement.
var ErrLost = errors.New("previous browser process exited")

// Connect starts the browser if needed, unless the caller still needs to hear
// that its previous process exited.
func (m *Machine) Connect(previous Connection, progress func(string)) (Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if previous.Lost() {
		return Connection{}, ErrLost
	}
	if m.running != nil && m.running.done == previous.Exited {
		m.lastUsed = time.Now()
		return previous, nil
	}
	endpoint, err := m.endpointLocked(progress)
	if err != nil {
		return Connection{}, err
	}
	return Connection{Endpoint: endpoint, Exited: m.running.done}, nil
}

// Endpoint is the browser's CDP address (ws://127.0.0.1:<port>/devtools/browser/<id>),
// after it installs and starts it when it must. Each call counts as use, so the browser
// stays up while it is driven. progress hears each step of a first install.
func (m *Machine) Endpoint(progress func(string)) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.endpointLocked(progress)
}

func (m *Machine) endpointLocked(progress func(string)) (string, error) {
	if m.stopped {
		return "", errors.New("the host is stopping, so the browser was not started")
	}
	m.lastUsed = time.Now()
	if m.running != nil {
		select {
		case <-m.running.done:
			log.Printf("browser: Chromium (pid %d) exited; starting it again", m.running.pid)
			m.keepVisits(m.running)
			m.running = nil
			m.Filter.Forget()
		default:
			return m.running.endpoint, nil
		}
	}
	if progress == nil {
		progress = func(string) {}
	}
	if m.Install == nil {
		return "", errors.New("this machine cannot install the browser")
	}
	t, err := m.Install(progress)
	if err != nil {
		return "", err
	}
	m.toolset = t
	env := m.environment()
	m.endLeftover()
	p, err := m.startChromium(t, env, progress)
	if err != nil {
		return "", err
	}
	// store-bounds: kind=key-value; count=1; size=20B; age=until-deleted; applied=on write
	if err := os.WriteFile(m.pidFile(), []byte(strconv.Itoa(p.pid)), 0o600); err != nil {
		log.Printf("browser: couldn't write down Chromium's pid: %v", err)
	}
	m.running = p
	m.startLoop()
	if p.watch != nil {
		go m.follow(p)
	}
	if p.below {
		go m.parkWindows(p)
	}
	m.changed(true, p.endpoint)
	started := "headless"
	if p.below {
		started = "with a window below the screen"
	}
	if p.webauthn {
		started += ", with WebAuthn for a software passkey"
	}
	log.Printf("browser: Chromium (pid %d) started %s, with the profile in %s", p.pid, started, m.Profile)
	return p.endpoint, nil
}

// start makes profile, empties its caches and starts exe on it as how says.
func (m *Machine) start(exe, profile string, env []string, how mode, progress func(string)) (*process, error) {
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, err
	}
	dropCaches(profile)
	dropDownloads(profile, downloadBytes)
	progress("Starting the browser")
	return m.launch(exe, profile, env, how)
}

// startChromium installs Chromium when needed and starts it.
func (m *Machine) startChromium(t Toolset, env []string, progress func(string)) (*process, error) {
	exe, err := m.locate(t, env)
	if err != nil || !executable(exe) {
		progress("Downloading Chromium")
		if err := m.installChromium(t, env); err != nil {
			return nil, err
		}
		if exe, err = m.locate(t, env); err != nil {
			return nil, err
		}
		if !executable(exe) {
			return nil, fmt.Errorf("Playwright installed no Chromium at %s", exe)
		}
	}
	how := mode{headed: m.localWindow, webauthn: m.webauthn}
	p, err := m.start(exe, m.Profile, env, how, progress)
	if err != nil && how.headed {
		// A window it cannot open is no reason to have no browser: headless, as always.
		log.Printf("browser: Chromium did not start with a window (%v); starting it headless", err)
		how.headed = false
		p, err = m.launch(exe, m.Profile, env, how)
	}
	if err != nil {
		return nil, fmt.Errorf("the browser did not start: %w", err)
	}
	return p, nil
}

// Passkeys gives the browser's pages WebAuthn until it stops (#4085), for a software
// passkey on a tab (Tabs.Passkey): it starts with none, as it has no passkeys of its own
// (#4084). A Chromium that runs with none stops now, with its cookies kept, and the next
// Endpoint starts it with WebAuthn, at a new address; its tabs close. It says whether it
// stopped one.
func (m *Machine) Passkeys() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return false
	}
	restarted := false
	if m.running != nil && !processExited(m.running.done) && !m.running.webauthn {
		m.stopLocked()
		restarted = true
	}
	m.webauthn = true
	return restarted
}

// Toolset is Node and @playwright/mcp as the last start installed them: what drives the
// browser at Endpoint's address. Empty before the first start.
func (m *Machine) Toolset() Toolset {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.toolset
}

// Running is whether Chromium is up now.
func (m *Machine) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running == nil {
		return false
	}
	select {
	case <-m.running.done:
		return false
	default:
		return true
	}
}

// Touch counts as use without starting anything: a client that watches the page.
func (m *Machine) Touch() {
	m.mu.Lock()
	m.lastUsed = time.Now()
	m.mu.Unlock()
}

// Stop closes Chromium, if it runs, and keeps the machine usable.
func (m *Machine) Stop() {
	m.mu.Lock()
	m.stopLocked()
	m.mu.Unlock()
}

// Shutdown closes Chromium and ends the idle loop for good: the host is stopping. A nil
// machine (a host made without New) has nothing to stop.
func (m *Machine) Shutdown() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopped = true
	m.stopLocked()
	stop, done := m.stopLoop, m.loopDone
	m.stopLoop, m.loopDone = nil, nil
	m.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
}

func (m *Machine) stopLocked() {
	if m.running == nil {
		return
	}
	m.running.stop()
	m.keepVisits(m.running)
	log.Printf("browser: Chromium (pid %d) stopped", m.running.pid)
	endpoint := m.running.endpoint
	m.running = nil
	// The next start is headless again, unless a site asks for a window (Headed), and has
	// no WebAuthn, unless an agent asks for a software passkey (Passkeys).
	m.webauthn = false
	// The pages are gone, and every value filled into them with the pages.
	m.Filter.Forget()
	os.Remove(m.pidFile())
	m.changed(false, endpoint)
}

// changed tells Changed, on its own goroutine, as mu is held.
func (m *Machine) changed(running bool, endpoint string) {
	if m.Changed != nil {
		go m.Changed(running, endpoint)
	}
}

// idle stops Chromium when it has not been used for IdleAfter and no agent holds or waits
// for its lease. It says whether it stopped it.
func (m *Machine) idle(now time.Time) bool {
	quiet := func() bool { return m.running != nil && now.Sub(m.lastUsed) >= IdleAfter }
	m.mu.Lock()
	ok := quiet()
	m.mu.Unlock()
	// Busy takes the lease book's lock, so it is asked with mu free.
	if !ok || m.Busy != nil && m.Busy() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !quiet() {
		return false
	}
	m.stopLocked()
	return true
}

// startLoop runs the idle check once a minute, and the sites' sweep once an hour, while the machine lives. Under mu.
func (m *Machine) startLoop() {
	if m.stopLoop != nil {
		return
	}
	stop, done := make(chan struct{}), make(chan struct{})
	m.stopLoop, m.loopDone = stop, done
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-tick.C:
				m.idle(now)
				m.sweepRunning(now)
			}
		}
	}()
}

func (m *Machine) environment() []string {
	env := os.Environ()
	if m.Env != nil {
		env = m.Env()
	}
	return append(withoutKey(env, "PLAYWRIGHT_BROWSERS_PATH"), "PLAYWRIGHT_BROWSERS_PATH="+m.Binaries)
}

// installChromium is `playwright-core install chromium` with the toolset's own Node, into
// Binaries. It needs no root: a Linux machine that lacks Chromium's libraries says so when
// it starts, and the person installs them (`playwright install-deps` needs sudo).
func (m *Machine) installChromium(t Toolset, env []string) error {
	if err := os.MkdirAll(m.Binaries, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.Node, t.CLI(), "install", "chromium")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return errors.New("downloading Chromium took more than ten minutes, so it was stopped")
	case strings.Contains(string(out), "No space left on device") || strings.Contains(string(out), "ENOSPC"):
		return syscall.ENOSPC
	case err != nil:
		return fmt.Errorf("downloading Chromium failed: %s", lastLine(string(out)))
	}
	return nil
}

// locateChromium asks playwright-core where its Chromium is, with the same
// PLAYWRIGHT_BROWSERS_PATH, so nothing here knows its folder layout.
func locateChromium(t Toolset, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.Node, "-e",
		`process.stdout.write(require(process.argv[1]).chromium.executablePath())`,
		filepath.Join(t.Packages, "playwright-core"))
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("couldn't find Playwright's Chromium: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// launchChromium starts Chromium with chromedp: headless, the kept profile, its debugging
// port on 127.0.0.1 and a port the system picks, so only this machine reaches it and the
// address has the browser's random id in its path. Its user agent says Chrome, not
// HeadlessChrome (#4060). It has no WebAuthn, as it cannot do passkeys (#4084), unless
// how asks for it, for a software passkey (#4085). Headed (#4272), it has a window
// off-screen instead, and its own user agent.
func launchChromium(exe, profile string, env []string, how mode) (*process, error) {
	if how.headed {
		p, _, err := startChromium(exe, profile, env, "", how)
		return p, err
	}
	if ua, ok := userAgents.Load(exe); ok {
		p, _, err := startChromium(exe, profile, env, ua.(string), how)
		return p, err
	}
	p, ua, err := startChromium(exe, profile, env, "", how)
	if err != nil || !strings.Contains(ua, "HeadlessChrome/") {
		return p, err
	}
	// The first start of this Chromium learns its user agent; the next starts use it.
	asChrome := headedUserAgent(ua)
	userAgents.Store(exe, asChrome)
	p.stop()
	<-p.done
	p, _, err = startChromium(exe, profile, env, asChrome, how)
	return p, err
}

// userAgents holds the headed user agent for each Chromium executable.
var userAgents sync.Map

// headedUserAgent is a headless Chromium's user agent as a headed Chrome says it. A
// checkout's bot check (Paddle's /pay, #4019) refuses HeadlessChrome; Sec-CH-UA and
// navigator.webdriver say nothing of headless already.
func headedUserAgent(ua string) string {
	return strings.Replace(ua, "HeadlessChrome/", "Chrome/", 1)
}

// startChromium starts Chromium, with userAgent when it is not empty, as how says, and says
// the user agent it has.
func startChromium(exe, profile string, env []string, userAgent string, how mode) (*process, string, error) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(exe),
		chromedp.UserDataDir(profile),
		chromedp.NoInheritEnv,
		chromedp.Env(env...),
		remote.WebSocket,
		chromedp.Flag("remote-debugging-address", "127.0.0.1"),
		chromedp.Flag("remote-debugging-port", "0"),
		// The browser is for people's sign-ins, not a test run: it keeps history and
		// does not say it is automated in every page.
		chromedp.Flag("enable-automation", false),
		// The profile's bound (#3727): the HTTP cache stays under this while it runs, and
		// dropCaches empties every cache before the next start.
		chromedp.Flag("disk-cache-size", strconv.Itoa(diskCacheBytes)),
	)
	if userAgent != "" {
		opts = append(opts, chromedp.UserAgent(userAgent))
	}
	if how.headed {
		opts = append(opts, headedOptions...)
	}
	return runChromium(opts, how, profile)
}

// runChromium starts the browser and places its window after the first tab opens.
func runChromium(opts []chromedp.ExecAllocatorOption, how mode, profile string) (*process, string, error) {
	if !how.webauthn {
		// The agents' browser has no passkeys of its own (#4084): headless, it has no
		// window for the passkey dialog and no Touch ID. With WebAuthn off in Blink,
		// PublicKeyCredential is not there, so a page does not wait on a dialog nobody
		// sees; agents use a password and TOTP (#3908). Only the flag, no script in pages.
		// A software passkey (#4085) starts it without the flag, and puts an authenticator
		// on the agent's tab, which answers with no dialog (passkey.go).
		opts = append(opts, chromedp.Flag("disable-blink-features", "WebAuth"))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancelCtx := chromedp.NewContext(allocCtx)
	stop := func() {
		// A graceful close first, so the profile's cookies are written; then the process.
		closing, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_ = chromedp.Cancel(closing)
		cancelCtx()
		cancelAlloc()
	}
	// The first Run starts the browser and opens its first tab; it does nothing else.
	started := func(context.Context, *chromedp.Target) (chromedp.Void, error) { return chromedp.Void{}, nil }
	if _, err := chromedp.Run(ctx, chromedp.Action[chromedp.Void](started)); err != nil {
		stop()
		return nil, "", err
	}
	b := chromedp.FromContext(ctx).Browser
	if b == nil || b.Process() == nil {
		stop()
		return nil, "", errors.New("chromedp has no browser process")
	}
	if how.headed {
		parkWindow(ctx)
	}
	version, err := chromedp.CallBrowser(ctx, cdpbrowser.GetVersion, cdp.Empty{})
	if err != nil {
		stop()
		return nil, "", err
	}
	endpoint, err := activePort(profile)
	if err != nil {
		stop()
		return nil, "", err
	}
	exited := make(chan struct{})
	go func() {
		// Keep waiting if the CDP context ends before Chromium is reaped.
		_ = chromedp.WaitClosed(context.WithoutCancel(ctx))
		close(exited)
	}()
	stopAndWait := func() {
		stop()
		<-exited
	}
	return &process{endpoint: endpoint, pid: b.Process().Pid, done: exited, stop: stopAndWait, below: how.headed, webauthn: how.webauthn, store: cdpStore{ctx},
		watch: func(opened func(string)) { watchPages(endpoint, opened) }}, version.UserAgent, nil
}

const offScreen = -32000

// parkWindow moves the first window mostly off the left edge and as far down
// as macOS permits. The one-point strip keeps the window available for takeover.
func parkWindow(ctx context.Context) {
	w, err := chromedp.Call(ctx, cdpbrowser.GetWindowForTarget, cdpbrowser.GetWindowForTargetParams{})
	if err == nil {
		left, top := int64(-(windowWidth - 1)), int64(belowScreen)
		_, err = chromedp.CallBrowser(ctx, cdpbrowser.SetWindowBounds,
			cdpbrowser.SetWindowBoundsParams{WindowID: w.WindowID, Bounds: &cdpbrowser.Bounds{Left: &left, Top: &top}})
	}
	if err != nil {
		log.Printf("browser: couldn't move the window below the screen: %v", err)
	}
}

// belowScreen is past the bottom of the display.
const belowScreen = 32000

// windowWidth and windowHeight are a headed window's size.
const (
	windowWidth  = 1280
	windowHeight = 800
)

// headedOptions open a window and keep its pages drawing when covered.
var headedOptions = []chromedp.ExecAllocatorOption{
	chromedp.Flag("headless", false),
	chromedp.Flag("hide-scrollbars", false),
	chromedp.Flag("window-position", fmt.Sprintf("%d,%d", offScreen, offScreen)),
	chromedp.WindowSize(windowWidth, windowHeight),
}

// activePort is the CDP address Chromium wrote in its profile's DevToolsActivePort:
// the port on the first line, the browser's path on the second.
func activePort(profile string) (string, error) {
	b, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		return "", fmt.Errorf("Chromium wrote no DevToolsActivePort: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 2 {
		return "", fmt.Errorf("Chromium's DevToolsActivePort is not whole: %q", string(b))
	}
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || port <= 0 {
		return "", fmt.Errorf("Chromium's DevToolsActivePort has no port: %q", lines[0])
	}
	path := strings.TrimSpace(lines[1])
	if !strings.HasPrefix(path, "/devtools/browser/") {
		return "", fmt.Errorf("Chromium's DevToolsActivePort has no browser path: %q", path)
	}
	return "ws://127.0.0.1:" + strconv.Itoa(port) + path, nil
}

// diskCacheBytes is the most the HTTP cache holds while Chromium runs.
const diskCacheBytes = 64 << 20

// cacheDirs are the profile's caches, relative to it: what Chromium makes again, and
// what grows with each site an agent opens. Sign-ins (cookies, Local Storage,
// IndexedDB) are not in them; Settings ▸ Browser and the sweep (bounds.go) clear those by site.
var cacheDirs = []string{
	"Default/Cache",
	"Default/Code Cache",
	"Default/GPUCache",
	"Default/DawnGraphiteCache",
	"Default/DawnWebGPUCache",
	"Default/Service Worker/CacheStorage",
	"Default/Service Worker/ScriptCache",
	"GPUPersistentCache",
	"GrShaderCache",
	"GraphiteDawnCache",
	"ShaderCache",
	"component_crx_cache",
}

// dropCaches empties the profile's caches before Chromium starts, so the profile keeps
// only its sign-ins from one start to the next (#3727). Chromium is not running then.
func dropCaches(profile string) {
	for _, dir := range cacheDirs {
		if err := os.RemoveAll(filepath.Join(profile, filepath.FromSlash(dir))); err != nil {
			log.Printf("browser: couldn't empty %s: %v", dir, err)
		}
	}
}

func (m *Machine) pidFile() string { return filepath.Join(filepath.Dir(m.Profile), "chromium.pid") }

// EndLeftover ends a Chromium that the last host left running (endLeftover) when the host
// starts (#5313), not at the first start of the browser: that browser can have a hand-off's
// window on the screen, and its window keeper ended with that host.
func (m *Machine) EndLeftover() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running == nil {
		m.endLeftover()
	}
}

// endLeftover ends a Chromium that a host which stopped without closing it left on a
// profile: a second one on the same profile hands its window to the first and exits.
// Chromium names its holder in SingletonLock ("<host>-<pid>"); only that pid, and only
// when it is the one this machine wrote down, is ended. Check the retired profile too
// so an upgrade can stop a leftover process without modifying its profile.
func (m *Machine) endLeftover() {
	b, err := os.ReadFile(m.pidFile())
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	os.Remove(m.pidFile())
	if err != nil || pid <= 1 {
		return
	}
	held := func(profile string) bool {
		lock, err := os.Readlink(filepath.Join(profile, "SingletonLock"))
		return err == nil && strings.HasSuffix(lock, "-"+strconv.Itoa(pid))
	}
	if !held(m.Profile) && !held(filepath.Join(filepath.Dir(m.Profile), "chrome-profile")) {
		return
	}
	if p, err := os.FindProcess(pid); err == nil && p.Signal(syscall.Signal(0)) == nil {
		log.Printf("browser: ending the Chromium (pid %d) a stopped host left running", pid)
		_ = p.Signal(syscall.SIGTERM)
		for i := 0; i < 50 && p.Signal(syscall.Signal(0)) == nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		_ = p.Signal(syscall.SIGKILL)
	}
}

func executable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}

func withoutKey(env []string, key string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return "it said nothing"
}
