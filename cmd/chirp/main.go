// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

// Command chirp is the one program both sides of a Chirp session run
// (docs/product-model.md). It shows this machine's code and link, and lets its
// user help someone else by typing theirs.
//
// It asks for consent in its own prompt and sends the answer (barahn/chirp#11).
// A session the owner allows is served by remotekit's stream.Runner over the
// owner socket, granted what the owner allowed and nothing more
// (barahn/chirp#12). The controller's side shows that screen in a window of its
// own with remotekit's stream.Viewer, decoded in Go, and sends the mouse and
// keyboard back over the same WebRTC session.
//
// Usage:
//
//	chirp -relay https://chirp.example.org -ice stun:turn.example.org:3478
//
// With no server given, with -relay or in CHIRP_RELAY, Chirp uses Fabrintek's
// relay, relay.usechirp.app, and its STUN server; anyone may run their own
// instead (docs/product-model.md, decision 5; docs/relay.md). The STUN and
// TURN servers are given with -ice or in CHIRP_ICE, and a TURN credential only
// in CHIRP_TURN_USERNAME and CHIRP_TURN_PASSWORD, never on the command line
// other users can read (docs/stun-turn.md). With a server of one's own and no
// -ice, the screen reaches only a controller on the same network. Nothing is
// written to disk to remember any of it (barahn/chirp#49).
//
// With -nostr, or CHIRP_NOSTR, a comma-separated list of Nostr relays
// (wss://...), sessions are signalled over those relays instead of through
// the Chirp server, which then only looks codes up (docs/product-model.md,
// decision 5; barahn/chirp#43). There is no default list yet.
//
// It speaks the system's language when it has a translation for it, English
// and Brazilian Portuguese so far (barahn/chirp#80). On Linux the language
// comes from LANGUAGE, LC_ALL, LC_MESSAGES or LANG, so LANGUAGE=pt_BR chirp
// shows it in Portuguese whatever the desktop's language.
package main

import (
	"context"
	"crypto/ed25519"
	"flag"
	"image"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/lang"

	"github.com/barahn/chirp/client"
	"github.com/barahn/chirp/cmd/chirp/internal/alert"
	"github.com/barahn/chirp/cmd/chirp/internal/privilege"
	"github.com/barahn/chirp/cmd/chirp/internal/ui"
	"github.com/barahn/chirp/cmd/chirp/internal/warm"
	"github.com/barahn/remotekit/bark"
	"github.com/barahn/remotekit/clipboard"
	"github.com/barahn/remotekit/stream"
	"github.com/barahn/remotekit/webrtc"
)

func main() {
	relay := flag.String("relay", os.Getenv("CHIRP_RELAY"), "address of the Chirp server, http or https (default $CHIRP_RELAY, else "+defaultRelay+")")
	iceList := flag.String("ice", os.Getenv("CHIRP_ICE"), "STUN and TURN servers, comma-separated (default $CHIRP_ICE, else "+defaultICE+" with the default server)")
	nostrList := flag.String("nostr", os.Getenv("CHIRP_NOSTR"), "Nostr relays to signal sessions over, comma-separated (default $CHIRP_NOSTR)")
	allowElevated := flag.Bool("allow-elevated", false, "run as administrator anyway, giving whoever is let in full control of this computer")
	flag.Parse()
	*relay, *iceList = withDefaults(*relay, *iceList)
	ice := iceConfig(*iceList, os.Getenv("CHIRP_TURN_USERNAME"), os.Getenv("CHIRP_TURN_PASSWORD"))

	if err := ui.UseLanguage(chooseLanguage(displayLanguages(), lang.SystemLocale().String())); err != nil {
		fyne.LogError("Chirp's translation could not be read; using English", err)
	}
	// If Fyne cannot open a window it says so only in its log, and then
	// neither shows anything nor exits (barahn/chirp#108). Chirp says why in
	// a message box, gives its code up, and exits.
	var release atomic.Pointer[func()]
	log.SetOutput(&windowFailure{out: os.Stderr, fatal: func(cause string) {
		released := make(chan struct{})
		go func() {
			defer close(released)
			if f := release.Load(); f != nil {
				(*f)()
			}
		}()
		alert.Show(ui.WindowFailure(cause))
		select {
		case <-released:
		case <-time.After(6 * time.Second):
		}
		os.Exit(1)
	}})
	// The ID is the one the macOS bundle carries (scripts/macapp). Fyne
	// keeps preferences under it, where the only one Chirp writes is
	// whether the bird is hidden (barahn/chirp#136, #49).
	a := app.NewWithID(appID)
	a.Settings().SetTheme(warm.New())
	a.SetIcon(warm.AppIcon)
	w := ui.New(a)

	// Whoever is let in acts with this process's rights. As administrator,
	// that is full control of the machine, past every UAC prompt, so Chirp
	// enforces unprivileged execution and will not show a code unless told
	// to explicitly via -allow-elevated; and then the consent prompt states so.
	if privilege.Elevated() {
		if !*allowElevated {
			w.ShowElevated()
			w.Window().ShowAndRun()
			return
		}
		w.Elevated = true
	}

	c, err := client.New(*relay)
	if err != nil {
		w.ShowNoServer(*relay)
		w.Window().ShowAndRun()
		return
	}
	c.Nostr = nostrConfig(*nostrList)

	ctx, stop := context.WithCancel(context.Background())
	w.Animate(ctx)
	owner := client.NewOwner(c, "", func(ev client.OwnerEvent) {
		fyne.Do(func() { w.ApplyOwner(ev) })
	})
	var serving runners
	owner.Serve = func(ctx context.Context, s *client.SessionConn) {
		r := newRunner(s, ice)
		tellOwner(w, &serving, r, s.ID)
		serving.add(s.ID, r)
		defer serving.remove(s.ID, r)
		_ = r.Serve(ctx, s)
	}
	ownerDone := make(chan struct{})
	go func() {
		defer close(ownerDone)
		_ = owner.Run(ctx)
	}()
	giveUp := func() {
		stop()
		<-ownerDone
	}
	release.Store(&giveUp)
	w.OnNewCode = owner.NewCode
	// Consent is given here and nowhere else: the user's own answer, from
	// Chirp's own prompt, sent as this machine (barahn/chirp#11).
	w.OnConsent = func(sessionID string, grant []string) {
		go func() {
			if _, err := owner.Answer(ctx, sessionID, grant); err != nil {
				fyne.Do(func() { w.AnswerFailed(len(grant) > 0) })
			}
		}()
	}
	// A permission turned off in the session bar stops at once, on this
	// machine, whatever the other end does (barahn/chirp#52).
	w.OnRevoke = serving.revoke
	// Files the owner sends from the session bar go to whoever is helping.
	w.OnSendFile = func(id, name string, f io.ReadSeeker, progress func(sent, total int64)) error {
		return serving.sendFile(ctx, id, name, f, progress)
	}
	// The tray icon shows only while a session is on. Fyne starts its
	// tray only as the app starts running, so it is set up now, hidden.
	tray := newSystemTray(a)
	tray.prepare()
	w.Tray = tray
	// Alerts go away on their own, one at a time (notify_linux.go).
	w.SetNotify(newNotifier(a))
	// During a session only the tray icon shows Chirp runs, and the
	// session bar stays above other windows.
	w.PinBar = pinBar
	// The consent prompt stays above other windows too, on the taskbar.
	w.KeepOnTop = keepOnTop
	w.Prefs = a.Preferences()
	// Its chirps, where the system can play them (barahn/chirp#81).
	w.Sound = newSoundPlayer()
	// The bird by the taskbar, where Chirp can draw it (barahn/chirp#136).
	if p := newPerch(); p != nil {
		w.Perch = p
	}
	// The relay ends a session only when its owner gives the registration
	// up, so ending one replaces the code and link too.
	w.OnEndSession = owner.NewCode

	// One attempt to help someone at a time. The callbacks run on Fyne's
	// goroutine, so cancelHelp needs no lock.
	cancelHelp := func() {}
	w.OnConnect = func(target, name string) {
		cancelHelp()
		var hctx context.Context
		hctx, cancelHelp = context.WithCancel(ctx)
		go c.Help(hctx, target, name, func(ev client.HelperEvent) {
			fyne.Do(func() { w.ApplyHelper(ev) })
		})
	}
	w.OnCancel = func() { cancelHelp() }
	// A session this machine is let into opens the other computer's screen
	// in a window of its own; ending it, or closing that window, gives up
	// the session like Cancel does.
	c.View = func(ctx context.Context, conn *client.SessionConn) {
		viewSession(ctx, conn, ice, w)
	}

	// Closing the window quits, and quitting gives the code and link up at
	// once (barahn/chirp#50): no tray icon keeps a live code behind the
	// user's back.
	w.Window().ShowAndRun()
	cancelHelp()
	stop()
	select {
	case <-ownerDone:
	case <-time.After(6 * time.Second):
	}
}

// runners are the sessions being served, by ID, so that a permission the
// owner turns off reaches the runner enforcing it.
type runners struct {
	mu sync.Mutex
	m  map[string]*stream.Runner
	// viewers is who is connected to each session, for the owner's files.
	viewers map[string]string
}

func (rs *runners) add(id string, r *stream.Runner) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.m == nil {
		rs.m = make(map[string]*stream.Runner)
	}
	rs.m[id] = r
}

func (rs *runners) remove(id string, r *stream.Runner) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.m[id] == r {
		delete(rs.m, id)
		delete(rs.viewers, id)
	}
}

// revoke withdraws permission from the session id, if it is still served.
// The runner stops it at once and tells the controller's Chirp.
func (rs *runners) revoke(id, permission string) {
	rs.mu.Lock()
	r := rs.m[id]
	rs.mu.Unlock()
	if r != nil {
		r.Revoke(permission)
	}
}

// viewer follows who is connected to the session id, so the owner's files
// go to the person helping now.
func (rs *runners) viewer(id string, r *stream.Runner, ev stream.ViewerEvent) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.m[id] != r {
		return
	}
	if rs.viewers == nil {
		rs.viewers = make(map[string]string)
	}
	switch ev.Kind {
	case stream.ViewerJoined, stream.ViewerStreaming:
		rs.viewers[id] = ev.ViewerID
	case stream.ViewerLeft:
		if rs.viewers[id] == ev.ViewerID {
			delete(rs.viewers, id)
		}
	}
}

// sendFile sends a file to whoever is helping in the session id.
func (rs *runners) sendFile(ctx context.Context, id, name string, f io.ReadSeeker, progress func(sent, total int64)) error {
	rs.mu.Lock()
	r, viewer := rs.m[id], rs.viewers[id]
	rs.mu.Unlock()
	if r == nil || viewer == "" {
		return stream.ErrNotConnected
	}
	_, err := r.SendFile(ctx, viewer, name, f, progress)
	return err
}

// clipboardAlert is what the owner is told of a clipboard sync.
func clipboardAlert(ev stream.ClipboardEvent) (ui.Alert, bool) {
	size := int64(ev.Size)
	switch {
	case ev.Direction == stream.ClipboardToHost && len(ev.Files) > 0:
		return ui.Alert{Kind: ui.AlertFilesPastedIn, Files: ev.Files, Size: size}, true
	case ev.Direction == stream.ClipboardFromHost && ev.TooLarge:
		return ui.Alert{Kind: ui.AlertFilesTooLarge, Files: ev.Files, Size: size}, true
	case ev.Direction == stream.ClipboardFromHost && len(ev.Files) > 0:
		return ui.Alert{Kind: ui.AlertFilesCopiedOut, Files: ev.Files, Size: size}, true
	case ev.Direction == stream.ClipboardToHost:
		return ui.Alert{Kind: ui.AlertPastedIn, Size: size}, true
	case ev.Direction == stream.ClipboardFromHost && ev.Concealed:
		return ui.Alert{Kind: ui.AlertPasswordHeld}, true
	case ev.Direction == stream.ClipboardFromHost:
		return ui.Alert{Kind: ui.AlertCopiedOut, Size: size}, true
	}
	return ui.Alert{}, false
}

// newRunner builds the runner for a session its owner has allowed.
//
// remotekit's runner enforces consent, not Chirp (HANDOFF §5.5): it is granted
// exactly what the owner allowed in the prompt, and withholds the screen until
// then. The screen goes over WebRTC only: the JPEG fallback through the relay
// is refused, since Chirp's viewer never uses it and the relay could see every
// frame.
//
// A session signalled over Nostr keeps input, clipboard and files on the data
// channel: every signal must fit a gift wrap, and the relays have no business
// carrying them even encrypted. It is also signed, with the keys the two
// Chirps proved to each other with the PAKE over the code's secret part
// (barahn/chirp#21): the runner signs its answers, and acts only on offers
// and candidates the controller signed. Neither the server nor the relays
// can then take part in the session. Through the trusted relay there is no
// PAKE, and so no keys: signed viewers stay off there (docs/product-model.md,
// decision 5).
//
// With the clipboard allowed, the runner syncs it both ways on its own, and
// never sends what a password manager marked as secret (barahn/chirp#134);
// main tells the owner of each sync. Files the person helping sends land in
// the Chirp folder in the owner's Downloads.
// tellOwner makes the runner report to the owner's window everything that
// happens in the session.
func tellOwner(w *ui.Window, serving *runners, r *stream.Runner, id string) {
	alert := func(a ui.Alert) { fyne.Do(func() { w.Alert(id, a) }) }
	// The owner is told of everything the person helping does with
	// the clipboard and files (barahn/chirp#134).
	r.OnClipboardEvent(func(ev stream.ClipboardEvent) {
		if a, ok := clipboardAlert(ev); ok {
			alert(a)
		}
	})
	r.OnFileSaved(func(f stream.ReceivedFile) {
		alert(ui.Alert{Kind: ui.AlertFileIn, Name: f.Name, Size: f.Size, Folder: filepath.Dir(f.Path)})
	})
	r.OnViewer(func(ev stream.ViewerEvent) { serving.viewer(id, r, ev) })
	r.OnCaptureUnavailable(func(stream.CaptureUnavailable) { fyne.Do(func() { w.CaptureUnavailable(id) }) })
}

func newRunner(s *client.SessionConn, ice webrtc.PeerConfig) *stream.Runner {
	r := stream.New(runnerConfig(s, ice))
	r.RequireScreenViewConsent(true)
	r.DisableRelayFallback(true)
	r.RequireDataChannel(s.Nostr)
	if peer := s.PeerKey; peer != nil {
		r.RequireSignedViewers(func(k ed25519.PublicKey) bool { return k.Equal(peer) })
	}
	// Grantable again, so no caller can hand the runner a withheld
	// permission it did not get through the prompt.
	r.Grant(client.Grantable(s.Permissions)...)
	return r
}

// runnerConfig is how this machine serves a session it allowed: its signed
// signals on the relay's time, which the session carries.
func runnerConfig(s *client.SessionConn, ice webrtc.PeerConfig) stream.Config {
	ice = sessionICE(ice, s.TURN)
	return stream.Config{ID: s.ID, PeerConfig: &ice, SigningKey: s.SigningKey, DownloadDir: receivedDir(), Clock: s.Clock}
}

// nostrConfig turns signalling over Nostr on when relays are given. The
// relays are checked when the contact is registered, not here.
func nostrConfig(list string) *client.NostrConfig {
	relays := splitList(list)
	if len(relays) == 0 {
		return nil
	}
	return &client.NostrConfig{Relays: relays}
}

// iceConfig builds the STUN and TURN servers sessions use. It is always
// explicit, and empty when none are given: remotekit's default would tell a
// third party about every session (docs/stun-turn.md).
// Fabrintek's public network: the relay a downloaded Chirp uses when it is
// given none, and the STUN server that goes with it (network/servers.json,
// docs/relay.md). There is no TURN by default: a TURN credential baked into
// every binary would work for anyone who unpacks one (docs/stun-turn.md,
// Credentials).
// appID names Chirp to the system, as the macOS bundle does.
const appID = "app.usechirp.chirp"

const (
	defaultRelay = "https://relay.usechirp.app"
	defaultICE   = "stun:relay.usechirp.app:3478"
)

// withDefaults fills in the public network for what was not given. The STUN
// server comes only with the default relay: someone who runs their own relay
// chose not to depend on Fabrintek, and a STUN server tells its operator
// that a session exists and from which addresses.
func withDefaults(relay, ice string) (string, string) {
	if strings.TrimSpace(relay) != "" {
		return relay, ice
	}
	if strings.TrimSpace(ice) == "" {
		ice = defaultICE
	}
	return defaultRelay, ice
}

func iceConfig(list, username, password string) webrtc.PeerConfig {
	return webrtc.PeerConfig{ICEServers: splitList(list), TURNUsername: username, TURNPassword: password}
}

// sessionICE adds the session's own TURN credential, from the relay, to the
// configured servers. PeerConfig holds one credential for all its servers, so
// a TURN server configured with a credential of its own (CHIRP_TURN_USERNAME)
// keeps it, and the session's is left out rather than handed to it.
func sessionICE(base webrtc.PeerConfig, turn *client.TURNCredential) webrtc.PeerConfig {
	if turn == nil || base.TURNUsername != "" {
		return base
	}
	base.ICEServers = append(slices.Clip(base.ICEServers), turn.URLs...)
	base.TURNUsername, base.TURNPassword = turn.Username, turn.Credential
	return base
}

// splitList reads a comma-separated list, never nil.
func splitList(list string) []string {
	items := []string{}
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s != "" {
			items = append(items, s)
		}
	}
	return items
}

// viewerConfig is how this machine views a session it was let into. Over
// Nostr the viewer signs its offers with the key the PAKE proved, and accepts
// answers only from the owner's (barahn/chirp#21); it goes by the name the
// owner's runner addresses it by, which its signed answers carry.
func viewerConfig(conn *client.SessionConn, ice webrtc.PeerConfig) stream.ViewerConfig {
	ice = sessionICE(ice, conn.TURN)
	cfg := stream.ViewerConfig{ID: "chirp-controller", AgentID: conn.ID, PeerConfig: &ice, DownloadDir: receivedDir(), Clock: conn.Clock}
	if conn.PeerKey != nil {
		cfg.ID, cfg.SigningKey, cfg.AgentKey = conn.ViewerID, conn.SigningKey, conn.PeerKey
	}
	return cfg
}

// viewSession shows a session this machine was let into, until it ends: the
// other computer's screen through remotekit's viewer, and the user's mouse and
// keyboard sent back over it, the clipboard synced both ways while the other
// person allows it, and files both ways. Whether any of it is applied is the
// other side's runner's decision, from what its user allowed.
func viewSession(ctx context.Context, conn *client.SessionConn, ice webrtc.PeerConfig, w *ui.Window) {
	v := stream.NewViewer(viewerConfig(conn, ice))
	opened := make(chan *ui.Remote, 1)
	fyne.Do(func() {
		// End closes this session's conn, which ends this Help and no
		// other; the viewer failing does the same.
		r := w.OpenRemote(func(ev bark.InputEvent) { _ = v.SendInput(ev) }, func() { _ = conn.Close() })
		r.SelectDisplay = v.SelectDisplay
		r.SendFile = func(name string, f io.ReadSeeker, progress func(sent, total int64)) error {
			_, err := v.SendFile(ctx, name, f, progress)
			return err
		}
		opened <- r
	})
	remote := <-opened
	defer fyne.Do(remote.Close)
	watch := watchForPicture(noPictureAfter, func() { remote.Notice(ui.NoticeNoDirectPath) })
	defer watch.stop()
	v.OnFrame(func(img *image.YCbCr) {
		watch.settled()
		remote.Show(img)
	})
	v.OnNotice(func(n stream.Notice) {
		watch.settled()
		remote.Notice(n.Type)
	})
	// The other computer's monitors, for the picker in the toolbar.
	v.OnDisplays(remote.Displays)
	sendFiles := func(list clipboard.FileList) error { return v.SendClipboardFiles(ctx, list) }
	sync := newClipSync(clipboard.NewManager(), 500*time.Millisecond, v.SendClipboard, sendFiles)
	v.OnPermissions(func(granted []string) {
		remote.Granted(granted)
		sync.granted(granted)
	})
	v.OnClipboard(sync.received)
	v.OnClipboardFiles(sync.receivedFiles)
	// Files the other person sends land in the Chirp folder in Downloads.
	v.OnFileOffer(func(stream.FileOffer) bool { return true })
	v.OnFileSaved(func(f stream.ReceivedFile) { remote.FileReceived(f.Name, filepath.Dir(f.Path)) })
	go sync.run(ctx)
	_ = v.Serve(ctx, conn)
}
