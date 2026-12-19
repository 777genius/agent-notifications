//go:build linux

// ABOUTME: Daemon server that maintains persistent D-Bus connection for click-to-focus notifications.
// ABOUTME: Listens on Unix socket for IPC requests and handles notification action callbacks.
package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/777genius/agent-notifications/internal/notification"
	"github.com/esiqveland/notify"
	"github.com/godbus/dbus/v5"
)

// Server is the notification daemon server
type Server struct {
	conn      *dbus.Conn
	notifier  notify.Notifier
	listener  net.Listener
	startTime time.Time

	// Focus context mapping: notification ID -> focus info
	focusCtx   map[uint32]FocusHints
	focusCtxMu sync.RWMutex

	// Replaceable notifications: session id -> id of that session's live
	// notification, passed as replaces_id on the session's next one. Kept in
	// memory only, so a daemon restart starts every session afresh.
	replaceIDs   map[string]uint32
	replaceIDsMu sync.Mutex
	// replaceLocks serialize lookup, send and record per session, so two
	// concurrent first notifications of one session cannot both be new.
	replaceLocks map[string]*sync.Mutex
	// Notification IDs belong to one D-Bus service owner, not to the daemon.
	// Serializing replaceable sends prevents concurrent sessions from
	// restoring stale IDs across a service restart.
	replaceSendMu      sync.Mutex
	replaceOwner       string
	replaceOwnerLookup func(context.Context) (string, bool)

	// Idle timeout for auto-shutdown
	idleTimeout  time.Duration
	lastActivity time.Time
	activityMu   sync.Mutex

	// Shutdown handling
	done     chan struct{}
	wg       sync.WaitGroup
	shutdown bool
	mu       sync.Mutex
}

// ServerConfig contains server configuration options
type ServerConfig struct {
	IdleTimeout time.Duration // Auto-shutdown after this duration of inactivity (0 = disabled)
}

// DefaultServerConfig returns the default server configuration
func DefaultServerConfig() ServerConfig {
	return ServerConfig{
		IdleTimeout: 5 * time.Minute,
	}
}

// NewServer creates a new daemon server
func NewServer(cfg ServerConfig) (*Server, error) {
	// Connect to D-Bus session bus
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("failed to connect to D-Bus session bus: %w", err)
	}

	s := &Server{
		conn:         conn,
		startTime:    time.Now(),
		focusCtx:     make(map[uint32]FocusHints),
		replaceIDs:   make(map[string]uint32),
		idleTimeout:  cfg.IdleTimeout,
		lastActivity: time.Now(),
		done:         make(chan struct{}),
	}

	// Create notifier with action callback
	notifier, err := notify.New(conn,
		notify.WithOnAction(s.onActionInvoked),
		notify.WithOnClosed(s.onNotificationClosed),
	)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to create notifier: %w", err)
	}
	s.notifier = notifier
	s.replaceOwnerLookup = s.notificationServiceOwner

	return s, nil
}

// Run starts the daemon server
func (s *Server) Run() error {
	socketPath := GetSocketPath()

	// Remove existing socket
	_ = os.Remove(socketPath)

	// Create listener
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("failed to create socket: %w", err)
	}
	s.listener = listener

	// Set socket permissions
	if err := os.Chmod(socketPath, 0600); err != nil {
		_ = listener.Close()
		return fmt.Errorf("failed to set socket permissions: %w", err)
	}

	// Write PID file
	pidPath := GetPidFilePath()
	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d", os.Getpid())), 0600); err != nil {
		log.Printf("[WARN] Failed to write PID file: %v", err)
	}

	log.Printf("[INFO] Daemon started, listening on %s", socketPath)

	// Handle signals
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// Start idle timeout checker if enabled
	if s.idleTimeout > 0 {
		s.wg.Add(1)
		go s.idleChecker()
	}

	// Strict actions use a raw D-Bus signal so their sender can be checked.
	// The legacy notifier callback does not expose signal sender identity.
	ready := make(chan struct{})
	s.wg.Add(1)
	go s.listenStrictActions(ready)
	<-ready

	// Accept connections
	s.wg.Add(1)
	go s.acceptLoop()

	// Wait for shutdown signal
	select {
	case sig := <-sigChan:
		log.Printf("[INFO] Received signal %v, shutting down", sig)
	case <-s.done:
		log.Printf("[INFO] Shutdown requested")
	}

	return s.Shutdown()
}

// acceptLoop accepts incoming connections
func (s *Server) acceptLoop() {
	defer s.wg.Done()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			s.mu.Lock()
			shutdown := s.shutdown
			s.mu.Unlock()

			if shutdown {
				return
			}
			log.Printf("[ERROR] Accept error: %v", err)
			continue
		}

		s.wg.Add(1)
		go s.handleConnection(conn)
	}
}

// handleConnection handles a single client connection
func (s *Server) handleConnection(conn net.Conn) {
	defer s.wg.Done()
	defer func() { _ = conn.Close() }()

	s.updateActivity()

	// Set read deadline
	if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		log.Printf("[ERROR] Failed to set read deadline: %v", err)
		return
	}

	// Read request
	decoder := json.NewDecoder(conn)
	var req Request
	if err := decoder.Decode(&req); err != nil {
		log.Printf("[ERROR] Failed to decode request: %v", err)
		s.sendError(conn, "invalid request")
		return
	}

	// Handle request
	var resp Response
	resp.Type = req.Type

	switch req.Type {
	case MessageTypeNotify, MessageTypeNotifyStrict:
		if req.Notify == nil || (req.Type == MessageTypeNotifyStrict && req.Notify.Strict == nil) ||
			(req.Type == MessageTypeNotify && req.Notify.Strict != nil) {
			s.sendError(conn, "missing or conflicting notify payload")
			return
		}
		if req.Type == MessageTypeNotifyStrict && !strictPeerMatchesOrigin(conn, req.Notify.Strict) {
			s.sendError(conn, "unverified_sender")
			return
		}
		notifyResp, err := s.handleNotification(req.Notify, req.Type == MessageTypeNotifyStrict)
		if err != nil {
			resp.Error = err.Error()
		} else {
			resp.Notify = notifyResp
		}

	case MessageTypePing:
		resp.Ping = &PingResponse{
			Version:      ProtocolVersion,
			Uptime:       int64(time.Since(s.startTime).Seconds()),
			Capabilities: []string{CapabilityNoFocus},
		}

	case MessageTypeStop:
		log.Printf("[INFO] Stop command received")
		resp.Ping = &PingResponse{
			Version: ProtocolVersion,
			Uptime:  int64(time.Since(s.startTime).Seconds()),
		}
		// Signal shutdown after sending response
		defer func() {
			s.mu.Lock()
			if !s.shutdown {
				s.shutdown = true
				close(s.done)
			}
			s.mu.Unlock()
		}()

	default:
		s.sendError(conn, "unknown message type")
		return
	}

	// Send response
	encoder := json.NewEncoder(conn)
	if err := encoder.Encode(resp); err != nil {
		log.Printf("[ERROR] Failed to encode response: %v", err)
	}
}

var notificationAppCounter atomic.Uint64

// Keep a stable AppName for replaceable session notifications so the server
// can update the same notification. Separate sessions and keyless events do
// not share the identity that makes GNOME group every daemon notification.
func notificationAppName(replaceKey string) string {
	if replaceKey != "" {
		sum := sha256.Sum256([]byte(replaceKey))
		return fmt.Sprintf("claude-notif-%x", sum[:8])
	}
	return fmt.Sprintf("claude-notif-%d-%d", os.Getpid(), notificationAppCounter.Add(1))
}

// handleNotification processes a notification request
func (s *Server) handleNotification(req *NotifyRequest, strict bool) (*NotifyResponse, error) {
	// Determine focus target
	focusTarget := req.FocusTarget
	if focusTarget == "" && !strict {
		focusTarget = GetTerminalName()
	}

	// Calculate timeout
	timeout := time.Duration(req.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	// Failure to validate an origin or the unique notification-server
	// owner leaves only a banner. Unauthenticated D-Bus ActionInvoked signals
	// must never activate a terminal, even with a known notification ID.
	strictAllowed := false
	strictOwner := ""
	if strict {
		op, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		strictAllowed = StrictTerminalAuthorized(op, req.Strict)
		if strictAllowed {
			strictOwner, strictAllowed = s.notificationServiceOwner(op)
		}
		cancel()
	}
	replaceKey := ""
	if !strict {
		replaceKey = req.ReplaceKey
	}
	n := notify.Notification{
		AppName:       notificationAppName(replaceKey),
		AppIcon:       req.AppIcon,
		Summary:       req.Title,
		Body:          req.Body,
		ExpireTimeout: timeout,
		Hints: map[string]dbus.Variant{
			"desktop-entry":  dbus.MakeVariant(GetNotificationDesktopEntryID(focusTarget)),
			"suppress-sound": dbus.MakeVariant(!strict || !req.StrictSound),
		},
	}

	focus := (strict && strictAllowed) || (!strict && !req.NoFocus)
	if focus {
		n.Actions = []notify.Action{{Key: "default", Label: "Focus Terminal"}}
	}
	if replaceKey != "" {
		// Keep owner validation, send and cache update together across sessions.
		s.replaceSendMu.Lock()
		defer s.replaceSendMu.Unlock()
		unlock := s.lockReplaceKey(replaceKey)
		defer unlock()
		s.refreshReplaceOwner()
		n.ReplacesID = s.replaceID(replaceKey)
	}

	// Send notification
	id, err := s.notifier.SendNotification(n)
	if err != nil {
		if replaceKey != "" {
			s.forgetReplaceKey(replaceKey)
		}
		return nil, fmt.Errorf("failed to send notification: %w", err)
	}
	if replaceKey != "" {
		s.rememberReplaceID(replaceKey, id)
	}

	// A strict callback owns only its verified snapshot. Legacy focus
	// paths retain their unchanged hints, without new agent authority.
	if !focus && n.ReplacesID != 0 {
		// The replaced notification's click target must not outlive it.
		s.focusCtxMu.Lock()
		delete(s.focusCtx, id)
		s.focusCtxMu.Unlock()
	}
	if focus {
		hints := FocusHints{
			TerminalName: focusTarget, FolderName: req.FocusFolder,
			ProjectPath: req.FocusProjectPath, IDEPID: req.FocusIDEPID,
			WindowID: req.FocusWindowID, WindowTitle: req.FocusWindowTitle,
			WezTermPaneID: req.FocusWezTermPaneID, WezTermSocket: req.FocusWezTermSocket,
			WarpFocusURL: req.FocusWarpURL, SwaySocket: req.FocusSwaySocket,
			AncestorPIDs: req.FocusAncestorPIDs, ZellijSession: req.FocusZellijSession,
			ZellijPaneID: req.FocusZellijPaneID, ZellijTabName: req.FocusZellijTabName,
			ZellijMode: req.FocusZellijMode,
		}
		if strict {
			captured := *req.Strict
			hints = FocusHints{Strict: &captured, StrictOwner: strictOwner}
		}
		s.focusCtxMu.Lock()
		s.focusCtx[id] = hints
		s.focusCtxMu.Unlock()
	}
	if strict {
		log.Printf("[INFO] Strict terminal notification sent: ID=%d, focus_enabled=%t", id, strictAllowed)
	} else {
		log.Printf("[INFO] Notification sent: ID=%d, focus_target=%s", id, focusTarget)
	}

	return &NotifyResponse{
		Success:        true,
		NotificationID: id,
		FocusEnabled:   strict && strictAllowed,
	}, nil
}

// takeLegacyFocus consumes only the current legacy snapshot. A concurrent
// strict registration or replay must never enter the unauthenticated callback.
func (s *Server) takeLegacyFocus(id uint32) (FocusHints, bool) {
	s.focusCtxMu.Lock()
	defer s.focusCtxMu.Unlock()
	hints, exists := s.focusCtx[id]
	if !exists || hints.Strict != nil {
		return FocusHints{}, false
	}
	delete(s.focusCtx, id)
	return hints, true
}

// onActionInvoked is called when a notification action is invoked.
func (s *Server) onActionInvoked(sig *notify.ActionInvokedSignal) {
	log.Printf("[INFO] ActionInvoked: ID=%d, Action=%s", sig.ID, sig.ActionKey)
	if sig.ActionKey != "default" {
		return
	}
	// The notify library does not expose the D-Bus sender. Strict snapshots
	// remain exclusively owned by the authenticated raw signal consumer.
	hints, exists := s.takeLegacyFocus(sig.ID)
	if !exists {
		return
	}
	log.Printf("[INFO] Attempting to focus: %s (folder: %s, window_id: %s, window_title: %q, wezterm_pane: %s, zellij: %s/%s mode=%s, sway_ancestors: %d)",
		hints.TerminalName, hints.FolderName, hints.WindowID, hints.WindowTitle, hints.WezTermPaneID,
		hints.ZellijSession, hints.ZellijPaneID, hints.ZellijMode, len(hints.AncestorPIDs))
	if err := TryFocusWithHints(hints); err != nil {
		log.Printf("[ERROR] Focus failed: %v", err)
	} else {
		log.Printf("[INFO] Focus succeeded")
	}
}

// notificationServiceOwner captures the D-Bus unique sender of the live
// notification service. A well-known name or a notification ID is not proof.
func (s *Server) notificationServiceOwner(ctx context.Context) (string, bool) {
	var owner string
	err := s.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, "org.freedesktop.Notifications").Store(&owner)
	return owner, err == nil && len(owner) > 1 && owner[0] == ':'
}

const strictActionQueueSize = 32

// takeStrictAction authenticates and consumes a snapshot before any slow
// activation. Close expiry and replay cannot discard an accepted snapshot.
func (s *Server) takeStrictAction(sig *dbus.Signal) *notification.TerminalTarget {
	if sig == nil || sig.Name != "org.freedesktop.Notifications.ActionInvoked" ||
		sig.Path != dbus.ObjectPath("/org/freedesktop/Notifications") || len(sig.Body) != 2 {
		return nil
	}
	id, okID := sig.Body[0].(uint32)
	action, okAction := sig.Body[1].(string)
	if !okID || !okAction || action != "default" {
		return nil
	}
	s.focusCtxMu.Lock()
	defer s.focusCtxMu.Unlock()
	hints, exists := s.focusCtx[id]
	if !exists || hints.Strict == nil || hints.StrictOwner == "" || hints.StrictOwner != sig.Sender {
		return nil
	}
	delete(s.focusCtx, id)
	return hints.Strict
}

// processStrictActions keeps ingress fast and activation serial. The listener
// owns this one worker, cancels its active context, and joins it before returning.
func (s *Server) processStrictActions(signals <-chan *dbus.Signal,
	activate func(context.Context, *notification.TerminalTarget) error) {
	ctx, cancel := context.WithCancel(context.Background())
	pending := make(chan *notification.TerminalTarget, strictActionQueueSize)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case target := <-pending:
				select {
				case <-s.done:
					return
				case <-ctx.Done():
					return
				default:
				}
				// Preserve the per-activation budget and revalidate consent,
				// installation and terminal identity when this job executes.
				op, stop := context.WithTimeout(ctx, 4*time.Second)
				err := activate(op, target)
				stop()
				if err != nil {
					log.Printf("[WARN] Strict terminal focus refused")
				} else {
					log.Printf("[INFO] Strict terminal focus succeeded")
				}
			}
		}
	}()
	defer func() {
		cancel()
		<-workerDone
	}()
	for {
		select {
		case <-s.done:
			return
		default:
		}
		select {
		case <-s.done:
			return
		case sig, open := <-signals:
			if !open {
				return
			}
			target := s.takeStrictAction(sig)
			if target == nil {
				continue
			}
			select {
			case <-s.done:
				return
			default:
			}
			select {
			case pending <- target:
			default:
				// Never block ingress behind OS work. Overflow is consumed
				// and refused, so it cannot be retried through a replay.
				log.Printf("[WARN] Strict terminal action queue full")
			}
		}
	}
}

// listenStrictActions receives the raw signal (including Sender) alongside
// the legacy library. It never acts on a guessed sender or a reused ID.
func (s *Server) listenStrictActions(ready chan<- struct{}) {
	defer s.wg.Done()
	signals := make(chan *dbus.Signal, 32)
	s.conn.Signal(signals)
	defer s.conn.RemoveSignal(signals)
	close(ready)
	s.processStrictActions(signals, ActivateStrictTerminal)
}

// expireStrictFocus deletes only the snapshot captured by the close event.
// An old timer must not remove a replacement notification which reused its ID.
func (s *Server) expireStrictFocus(id uint32, snapshot FocusHints) {
	s.focusCtxMu.Lock()
	defer s.focusCtxMu.Unlock()
	current, exists := s.focusCtx[id]
	if exists && current.Strict != nil && current.Strict == snapshot.Strict &&
		current.StrictOwner == snapshot.StrictOwner {
		delete(s.focusCtx, id)
	}
}

// lockReplaceKey holds key's send lock until the returned func is called.
func (s *Server) lockReplaceKey(key string) func() {
	s.replaceIDsMu.Lock()
	if s.replaceLocks == nil {
		s.replaceLocks = make(map[string]*sync.Mutex)
	}
	lock, ok := s.replaceLocks[key]
	if !ok {
		lock = &sync.Mutex{}
		s.replaceLocks[key] = lock
	}
	s.replaceIDsMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// refreshReplaceOwner drops all old IDs when the unique D-Bus owner changes
// or cannot be established. Fail safe with a new banner, never overwrite a
// different session's notification after a desktop service restart.
func (s *Server) refreshReplaceOwner() {
	if s.replaceOwnerLookup == nil { // Only test servers omit a real D-Bus connection.
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	owner, ok := s.replaceOwnerLookup(ctx)
	if !ok || len(owner) < 2 || owner[0] != ':' {
		owner = ""
	}
	s.replaceIDsMu.Lock()
	changed := owner == "" || owner != s.replaceOwner
	if changed {
		clear(s.replaceIDs)
	}
	s.replaceOwner = owner
	s.replaceIDsMu.Unlock()
	if changed {
		// Preserve strict click targets verified against the current owner,
		// including those created before the first replacement request.
		// Unverified or previous-owner targets may refer to recycled IDs.
		s.focusCtxMu.Lock()
		for id, hints := range s.focusCtx {
			if owner == "" || hints.Strict == nil || hints.StrictOwner != owner {
				delete(s.focusCtx, id)
			}
		}
		s.focusCtxMu.Unlock()
	}
}

// replaceID returns the id of the live notification that key's next
// notification replaces, or 0 when there is none.
func (s *Server) replaceID(key string) uint32 {
	s.replaceIDsMu.Lock()
	defer s.replaceIDsMu.Unlock()
	return s.replaceIDs[key]
}

// rememberReplaceID records id as key's live notification. Per the
// freedesktop spec a replacement returns the replaced id, but a server that
// ignores replaces_id returns a new one; the newest id is the one to replace.
func (s *Server) rememberReplaceID(key string, id uint32) {
	s.replaceIDsMu.Lock()
	defer s.replaceIDsMu.Unlock()
	if s.replaceIDs == nil {
		s.replaceIDs = make(map[string]uint32)
	}
	s.replaceIDs[key] = id
}

// forgetReplaceKey makes key's next notification a new one.
func (s *Server) forgetReplaceKey(key string) {
	s.replaceIDsMu.Lock()
	defer s.replaceIDsMu.Unlock()
	delete(s.replaceIDs, key)
}

// forgetReplaceID drops every key whose live notification is id. A closed
// notification cannot be replaced, so the session's next one is new.
func (s *Server) forgetReplaceID(id uint32) {
	s.replaceIDsMu.Lock()
	defer s.replaceIDsMu.Unlock()
	for key, live := range s.replaceIDs {
		if live == id {
			delete(s.replaceIDs, key)
		}
	}
}

// onNotificationClosed is called when a notification is closed.
func (s *Server) onNotificationClosed(sig *notify.NotificationClosedSignal) {
	s.forgetReplaceID(sig.ID)
	s.focusCtxMu.Lock()
	hints, exists := s.focusCtx[sig.ID]
	if !exists || hints.Strict == nil {
		delete(s.focusCtx, sig.ID)
		s.focusCtxMu.Unlock()
		return
	}
	s.focusCtxMu.Unlock()
	// Some servers emit NotificationClosed before ActionInvoked. Keep the
	// same brief window; accepted snapshots are already owned by the worker.
	time.AfterFunc(2*time.Second, func() {
		s.expireStrictFocus(sig.ID, hints)
	})
}

// updateActivity updates the last activity timestamp
func (s *Server) updateActivity() {
	s.activityMu.Lock()
	s.lastActivity = time.Now()
	s.activityMu.Unlock()
}

// idleChecker monitors for idle timeout
func (s *Server) idleChecker() {
	defer s.wg.Done()

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.activityMu.Lock()
			idle := time.Since(s.lastActivity)
			s.activityMu.Unlock()

			if idle >= s.idleTimeout {
				log.Printf("[INFO] Idle timeout reached (%v), shutting down", s.idleTimeout)
				s.mu.Lock()
				if !s.shutdown {
					s.shutdown = true
					close(s.done)
				}
				s.mu.Unlock()
				return
			}

		case <-s.done:
			return
		}
	}
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown() error {
	s.mu.Lock()
	if s.shutdown {
		s.mu.Unlock()
		return nil
	}
	s.shutdown = true
	close(s.done)
	s.mu.Unlock()

	// Close listener
	if s.listener != nil {
		_ = s.listener.Close()
	}

	// Wait for goroutines with timeout
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		log.Printf("[WARN] Shutdown timeout, forcing exit")
	}

	// Close notifier
	if s.notifier != nil {
		_ = s.notifier.Close()
	}

	// Close D-Bus connection
	if s.conn != nil {
		_ = s.conn.Close()
	}

	// Clean up socket and PID files
	_ = os.Remove(GetSocketPath())
	_ = os.Remove(GetPidFilePath())

	log.Printf("[INFO] Daemon stopped")
	return nil
}

// sendError sends an error response
func (s *Server) sendError(conn net.Conn, msg string) {
	resp := Response{Error: msg}
	encoder := json.NewEncoder(conn)
	if err := encoder.Encode(resp); err != nil {
		log.Printf("[ERROR] Failed to send error response: %v", err)
	}
}
