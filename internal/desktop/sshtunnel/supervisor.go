package sshtunnel

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/platform"
)

// The supervisor runs `ssh -N` local forwards: health, bounded reconnect, and
// cleanup. Tokens are loaded from the secret store only for the loopback
// health check and are removed from every error string.

type HostKeyPreview struct {
	Host          string `json:"host"`
	CanonicalHost string `json:"canonicalHost"`
	Port          uint16 `json:"port"`
	KeyType       string `json:"keyType"`
	PublicKey     string `json:"publicKey"`
	Fingerprint   string `json:"fingerprint"`
}

type TrustHostKeyInput struct {
	Host          string `json:"host"`
	CanonicalHost string `json:"canonicalHost"`
	Port          uint16 `json:"port"`
	KeyType       string `json:"keyType"`
	PublicKey     string `json:"publicKey"`
	Fingerprint   string `json:"fingerprint"`
}

// TunnelSpec is a normalized start request (see NormalizeSpec).
type TunnelSpec struct {
	ProfileID          string
	User               string
	Host               string
	SSHPort            uint16
	IdentityFile       string // "" when none
	RemoteHost         string
	RemotePort         uint16
	LocalPort          uint16 // 0: any free port
	HostKeyFingerprint string
}

type TunnelState string

const (
	stateConnecting   TunnelState = "connecting"
	stateReconnecting TunnelState = "reconnecting"
	stateReady        TunnelState = "ready"
	stateFailed       TunnelState = "failed"
	stateStopped      TunnelState = "stopped"
)

// TunnelStatus is the `ssh-tunnel:status` event payload.
type TunnelStatus struct {
	ProfileID string      `json:"profileId"`
	Status    TunnelState `json:"status"`
	LocalURL  *string     `json:"localUrl"`
	LocalPort *uint16     `json:"localPort"`
	Error     *string     `json:"error"`
	Attempt   uint32      `json:"attempt"`
}

type PreviewForwardPayload struct {
	ProfileID  string `json:"profileId"`
	RemotePort uint16 `json:"remotePort"`
	LocalPort  uint16 `json:"localPort"`
}

type LoadedSSHSecret struct {
	ProfileID string `json:"profileId"`
	Token     string `json:"token"`
}

type timing struct {
	portWait       time.Duration
	healthAttempts int
	healthInterval time.Duration
	// maxRetryableAttempts 0 keeps retrying retryable failures. Tests set a bound.
	maxRetryableAttempts uint32
	backoffMs            func(attempt uint32) uint64
	previewWait          time.Duration
}

func productionTiming() timing {
	return timing{
		portWait:       15 * time.Second,
		healthAttempts: 8,
		healthInterval: 500 * time.Millisecond,
		backoffMs:      backoffDelayMs,
		previewWait:    8 * time.Second,
	}
}

type runningTunnel struct {
	generation uint64
	specKey    string
	stop       *stopSignal
	done       chan struct{}
}

type previewForward struct {
	remotePort uint16
	child      *sshChild
}

type prepared struct {
	profileID string
	key       string
	forward   forwardSpec
}

// Supervisor owns every tunnel and preview forward of the desktop app.
type Supervisor struct {
	dir     string
	program string
	secrets *secretStore
	emit    func(TunnelStatus)
	timing  timing

	mu              sync.Mutex
	tunnels         map[string]*runningTunnel
	statuses        map[string]TunnelStatus
	tunnelForwards  map[string]forwardSpec // captured when the tunnel is ready
	previews        map[string][]*previewForward
	previewStarting map[string]bool
	nextGeneration  uint64
	shuttingDown    bool
}

func newSupervisor(dir, program string, secrets *secretStore, emit func(TunnelStatus), t timing) *Supervisor {
	return &Supervisor{
		dir:             dir,
		program:         program,
		secrets:         secrets,
		emit:            emit,
		timing:          t,
		tunnels:         map[string]*runningTunnel{},
		statuses:        map[string]TunnelStatus{},
		tunnelForwards:  map[string]forwardSpec{},
		previews:        map[string][]*previewForward{},
		previewStarting: map[string]bool{},
	}
}

func (s *Supervisor) knownHostsPath() string { return filepath.Join(s.dir, "known_hosts") }

func (s *Supervisor) StoreSecret(profileID, token string) error {
	return s.secrets.set(profileID, token)
}

func (s *Supervisor) DeleteSecret(profileID string) error { return s.secrets.delete(profileID) }

func (s *Supervisor) LoadSecrets(profileIDs []string) ([]LoadedSSHSecret, error) {
	loaded := []LoadedSSHSecret{}
	for _, id := range profileIDs {
		token, ok, err := s.secrets.get(id)
		if err != nil {
			return nil, err
		}
		if ok {
			loaded = append(loaded, LoadedSSHSecret{ProfileID: id, Token: token})
		}
	}
	return loaded, nil
}

func (s *Supervisor) Preview(user, host string, port uint16) (HostKeyPreview, error) {
	user, host, port, err := validateEndpoint(user, host, port)
	if err != nil {
		return HostKeyPreview{}, err
	}
	canonicalHost, canonicalPort := resolveEndpoint(user, host, port)
	scanned, err := scanHostKey(canonicalHost, canonicalPort)
	if err != nil {
		return HostKeyPreview{}, err
	}
	return HostKeyPreview{
		Host:          host,
		CanonicalHost: canonicalHost,
		Port:          canonicalPort,
		KeyType:       scanned.keyType,
		PublicKey:     scanned.publicKey,
		Fingerprint:   scanned.fingerprint,
	}, nil
}

func (s *Supervisor) Trust(input TrustHostKeyInput) error {
	if _, _, _, err := validateEndpoint(input.Host, input.Host, input.Port); err != nil {
		return err
	}
	if err := ValidateHost(input.CanonicalHost); err != nil {
		return err
	}
	switch input.KeyType {
	case "ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
	default:
		return errors.New("Unsupported SSH host key type.")
	}
	hosts := []hostPort{{input.Host, input.Port}}
	if input.CanonicalHost != input.Host {
		hosts = append(hosts, hostPort{input.CanonicalHost, input.Port})
	}
	return upsertTrustedKey(s.knownHostsPath(), hosts, input.KeyType, input.PublicKey, input.Fingerprint)
}

func (s *Supervisor) TestAuth(user, host string, port uint16, identityFile *string, fingerprint string) (string, error) {
	user, host, port, err := validateEndpoint(user, host, port)
	if err != nil {
		return "", err
	}
	identity, err := identityFilePath(identityFile)
	if err != nil {
		return "", err
	}
	if err := s.ensurePinned(host, port, fingerprint); err != nil {
		return "", err
	}
	args := buildExecArgs(user, host, port, identity, s.knownHostsPath(), "echo JEAN_SSH_OK && uname -sm")
	cmd := platform.SilentCommand(s.program, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = waitDelay
	if err := runToExit(cmd); err != nil {
		return "", errors.New(spawnError(err))
	}
	detail := sanitizeDetail(stderr.String())
	if !cmd.ProcessState.Success() {
		return "", errors.New(failureMessage(classifySSHFailure(detail), detail))
	}
	lines := splitLines(stdout.String())
	okSeen := false
	reply := "SSH connection OK"
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "JEAN_SSH_OK" {
			okSeen = true
		}
	}
	if !okSeen {
		return "", errors.New("SSH connected, but the test command gave no reply.")
	}
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" && line != "JEAN_SSH_OK" {
			reply = line
			break
		}
	}
	return reply, nil
}

// Start launches (or keeps) the tunnel for spec.ProfileID. It returns once
// the supervisor goroutine runs; status arrives as events.
func (s *Supervisor) Start(spec TunnelSpec) error {
	s.mu.Lock()
	if running, ok := s.tunnels[spec.ProfileID]; ok && !running.stop.stopped() && sameForward(running.specKey, spec) {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	p, err := s.prepare(spec)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return errors.New("Jean is shutting down.")
	}
	if running, ok := s.tunnels[p.profileID]; ok && running.specKey == p.key && !running.stop.stopped() {
		s.mu.Unlock()
		return nil
	}
	s.nextGeneration++
	run := &runningTunnel{
		generation: s.nextGeneration,
		specKey:    p.key,
		stop:       newStopSignal(),
		done:       make(chan struct{}),
	}
	previous := s.tunnels[p.profileID]
	s.tunnels[p.profileID] = run
	if previous != nil {
		previous.stop.stop()
	}
	s.mu.Unlock()

	go func() {
		defer close(run.done)
		s.supervise(p, run)
	}()
	if previous != nil {
		<-previous.done
	}
	return nil
}

// StartAndWaitReady starts the tunnel and waits until it is ready, failed,
// or stopped.
func (s *Supervisor) StartAndWaitReady(spec TunnelSpec, timeout time.Duration) (TunnelStatus, error) {
	if err := s.Start(spec); err != nil {
		return TunnelStatus{}, err
	}
	deadline := time.Now().Add(timeout)
	for {
		if status, ok := s.status(spec.ProfileID); ok {
			switch status.Status {
			case stateReady:
				return status, nil
			case stateFailed, stateStopped:
				if status.Error != nil {
					return TunnelStatus{}, errors.New(*status.Error)
				}
				return TunnelStatus{}, errors.New("SSH tunnel failed.")
			}
		}
		if !time.Now().Before(deadline) {
			return TunnelStatus{}, errors.New("Timed out waiting for the SSH tunnel.")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Supervisor) Stop(profileID string) {
	s.mu.Lock()
	previews := s.previews[profileID]
	delete(s.previews, profileID)
	delete(s.tunnelForwards, profileID)
	running := s.tunnels[profileID]
	delete(s.tunnels, profileID)
	if running != nil {
		running.stop.stop()
	}
	s.mu.Unlock()
	reapPreviewForwards(previews)
	if running != nil {
		<-running.done
	}
}

// Shutdown stops every tunnel and preview forward and refuses new ones.
func (s *Supervisor) Shutdown() {
	s.mu.Lock()
	s.shuttingDown = true
	var previews []*previewForward
	for _, items := range s.previews {
		previews = append(previews, items...)
	}
	clear(s.previews)
	clear(s.tunnelForwards)
	var running []*runningTunnel
	for _, r := range s.tunnels {
		r.stop.stop()
		running = append(running, r)
	}
	clear(s.tunnels)
	s.mu.Unlock()
	reapPreviewForwards(previews)
	for _, r := range running {
		<-r.done
	}
}

// EnsurePreviewForward opens 127.0.0.1:<remotePort> on this computer and
// forwards it to the SSH server's 127.0.0.1:<remotePort>. The local port is
// the remote port so in-page localhost links stay on the forward.
func (s *Supervisor) EnsurePreviewForward(profileID string, remotePort uint16) (PreviewForwardPayload, error) {
	if err := validateProfileID(profileID); err != nil {
		return PreviewForwardPayload{}, err
	}
	if err := ValidatePort(remotePort, "Preview port"); err != nil {
		return PreviewForwardPayload{}, err
	}
	payload := PreviewForwardPayload{ProfileID: profileID, RemotePort: remotePort, LocalPort: remotePort}
	key := profileID + ":" + strconv.Itoa(int(remotePort))

	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return PreviewForwardPayload{}, errors.New("Jean is shutting down.")
	}
	if s.previewStarting[key] {
		s.mu.Unlock()
		return PreviewForwardPayload{}, fmt.Errorf("The remote preview forward for port %d is already starting. Retry in a moment.", remotePort)
	}
	status, hasStatus := s.statuses[profileID]
	if message, blocked := previewBlocked(status, hasStatus); blocked {
		s.mu.Unlock()
		return PreviewForwardPayload{}, errors.New(message)
	}
	if status.LocalPort != nil && *status.LocalPort == remotePort {
		s.mu.Unlock()
		return PreviewForwardPayload{}, fmt.Errorf("Port %d is already used by the Jean SSH tunnel on this computer, so the remote preview forward could not start. Jean left this computer's server untouched.", remotePort)
	}
	list := s.previews[profileID]
	for i, preview := range list {
		if preview.remotePort != remotePort {
			continue
		}
		if preview.child.running() {
			s.mu.Unlock()
			return payload, nil
		}
		s.previews[profileID] = append(list[:i:i], list[i+1:]...)
		break
	}
	base, hasBase := s.tunnelForwards[profileID]
	if !hasBase {
		s.mu.Unlock()
		return PreviewForwardPayload{}, errors.New("The SSH tunnel is missing connection details, so Jean cannot preview the remote host. Reconnect the tunnel and try again.")
	}
	if message, failed := localBindFailure(remotePort); failed {
		s.mu.Unlock()
		return PreviewForwardPayload{}, errors.New(message)
	}
	s.previewStarting[key] = true
	program, wait := s.program, s.timing.previewWait
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.previewStarting, key)
		s.mu.Unlock()
	}()

	args := buildForwardArgs(previewForwardSpec(base, remotePort))
	log.Printf("Opening SSH preview forward profile=%s remote_port=%d", profileID, remotePort)
	child, err := spawnSSH(program, args)
	if err != nil {
		return PreviewForwardPayload{}, err
	}
	if !waitForLocalPort(remotePort, newStopSignal(), child, wait) {
		return PreviewForwardPayload{}, errors.New(previewExitError(child, remotePort))
	}

	s.mu.Lock()
	current, hasCurrent := s.statuses[profileID]
	if _, blocked := previewBlocked(current, hasCurrent); s.shuttingDown || blocked {
		s.mu.Unlock()
		child.killAndReap()
		return PreviewForwardPayload{}, errors.New("The SSH tunnel is no longer ready, so Jean did not keep the remote preview forward.")
	}
	s.previews[profileID] = append(s.previews[profileID], &previewForward{remotePort: remotePort, child: child})
	s.mu.Unlock()
	return payload, nil
}

// ReleasePreviewForwards stops preview forwards. keepProfileID retains one
// profile's forwards when the desktop switches between SSH hosts.
func (s *Supervisor) ReleasePreviewForwards(keepProfileID *string) {
	s.mu.Lock()
	var taken []*previewForward
	for id, items := range s.previews {
		if keepProfileID != nil && *keepProfileID == id {
			continue
		}
		taken = append(taken, items...)
		delete(s.previews, id)
	}
	s.mu.Unlock()
	reapPreviewForwards(taken)
}

func (s *Supervisor) ListStatus() []TunnelStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]TunnelStatus, 0, len(s.statuses))
	for _, status := range s.statuses {
		list = append(list, status)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ProfileID < list[j].ProfileID })
	return list
}

func (s *Supervisor) status(profileID string) (TunnelStatus, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status, ok := s.statuses[profileID]
	return status, ok
}

func (s *Supervisor) prepare(spec TunnelSpec) (prepared, error) {
	if err := validateProfileID(spec.ProfileID); err != nil {
		return prepared{}, err
	}
	user, host, port, err := validateEndpoint(spec.User, spec.Host, spec.SSHPort)
	if err != nil {
		return prepared{}, err
	}
	spec.User, spec.Host, spec.SSHPort = user, host, port
	if err := ValidateHost(spec.RemoteHost); err != nil {
		return prepared{}, err
	}
	if err := ValidatePort(spec.RemotePort, "Jean port"); err != nil {
		return prepared{}, err
	}
	fingerprint := strings.TrimSpace(spec.HostKeyFingerprint)
	if fingerprint == "" {
		return prepared{}, errors.New("Confirm the SSH host key fingerprint first.")
	}
	if err := s.ensurePinned(spec.Host, spec.SSHPort, fingerprint); err != nil {
		return prepared{}, err
	}
	// Advisory only, as in Rust: the tunnel connects to spec.Host.
	if canonicalHost, canonicalPort := resolveEndpoint(spec.User, spec.Host, spec.SSHPort); canonicalHost != spec.Host || canonicalPort != spec.SSHPort {
		_ = s.ensurePinned(canonicalHost, canonicalPort, fingerprint)
	}
	localPort, err := chooseLocalPort(spec.LocalPort)
	if err != nil {
		return prepared{}, err
	}
	return prepared{
		profileID: spec.ProfileID,
		key:       specKey(spec, localPort),
		forward: forwardSpec{
			user:           spec.User,
			host:           spec.Host,
			sshPort:        spec.SSHPort,
			identityFile:   spec.IdentityFile,
			remoteHost:     spec.RemoteHost,
			remotePort:     spec.RemotePort,
			localPort:      localPort,
			knownHostsFile: s.knownHostsPath(),
		},
	}, nil
}

func (s *Supervisor) ensurePinned(host string, port uint16, fingerprint string) error {
	if trustedFingerprintMatches(s.knownHostsPath(), host, port, fingerprint) {
		return nil
	}
	return errors.New("SSH host key is not trusted yet. Confirm the server fingerprint before connecting.")
}

// outcome of one ssh run: stopped, or exited with a failure class.
type outcome struct {
	stopped bool
	class   failureClass
	detail  string
}

func (s *Supervisor) supervise(p prepared, run *runningTunnel) {
	var attempt uint32
	defer func() {
		s.mu.Lock()
		if current := s.tunnels[p.profileID]; current != nil && current.generation == run.generation {
			delete(s.tunnels, p.profileID)
		}
		s.mu.Unlock()
	}()
	for {
		if run.stop.stopped() {
			s.publish(p, run.generation, stateStopped, "", attempt)
			return
		}
		label := stateConnecting
		if attempt > 0 {
			label = stateReconnecting
		}
		s.publish(p, run.generation, label, "", attempt)
		result := s.runOnce(p, run, &attempt)
		if result.stopped {
			s.publish(p, run.generation, stateStopped, "", attempt)
			return
		}
		message := failureMessage(result.class, result.detail)
		if _, retry := decideAfterFailure(result.class, attempt+1); !retry {
			s.publish(p, run.generation, stateFailed, message, attempt)
			return
		}
		attempt++
		if limit := s.timing.maxRetryableAttempts; limit > 0 && attempt >= limit {
			s.publish(p, run.generation, stateFailed, message, attempt)
			return
		}
		s.publish(p, run.generation, stateReconnecting, message, attempt)
		if !sleepInterruptible(time.Duration(s.timing.backoffMs(attempt))*time.Millisecond, run.stop) {
			s.publish(p, run.generation, stateStopped, "", attempt)
			return
		}
	}
}

func (s *Supervisor) runOnce(p prepared, run *runningTunnel, attempt *uint32) outcome {
	token, ok, err := s.secrets.get(p.profileID)
	if err != nil {
		return outcome{class: failureAuth, detail: err.Error()}
	}
	if !ok {
		return outcome{class: failureAuth, detail: "Access token is not stored for this SSH profile."}
	}

	child, err := spawnSSH(s.program, buildForwardArgs(p.forward))
	if err != nil {
		class := failureRetryable
		if strings.Contains(err.Error(), "not installed") {
			class = failureMissingBinary
		}
		return outcome{class: class, detail: err.Error()}
	}

	if !waitForLocalPort(p.forward.localPort, run.stop, child, s.timing.portWait) {
		child.killAndReap()
		if run.stop.stopped() {
			return outcome{stopped: true}
		}
		detail := child.finish()
		return outcome{class: classifySSHFailure(detail), detail: detail}
	}

	lastHealth := ""
	healthy := false
	for range s.timing.healthAttempts {
		if run.stop.stopped() {
			child.killAndReap()
			return outcome{stopped: true}
		}
		err := checkHealth(p.forward.localPort, token)
		if err == nil {
			healthy = true
			break
		}
		lastHealth = err.Error()
		if classifyHealthFailure(lastHealth) == failureAuth {
			child.killAndReap()
			return outcome{class: failureAuth, detail: lastHealth}
		}
		if !sleepInterruptible(s.timing.healthInterval, run.stop) {
			child.killAndReap()
			return outcome{stopped: true}
		}
	}
	if !healthy {
		child.killAndReap()
		detail := lastHealth
		if detail == "" {
			detail = child.finish()
		}
		return outcome{class: failureRetryable, detail: detail}
	}

	*attempt = 0
	s.publish(p, run.generation, stateReady, "", 0)
	select {
	case <-run.stop.ch:
		child.killAndReap()
		return outcome{stopped: true}
	case <-child.exited:
		detail := child.finish()
		class := failureRetryable
		if !child.succeeded() {
			class = classifySSHFailure(detail)
		}
		return outcome{class: class, detail: detail}
	}
}

func (s *Supervisor) publish(p prepared, generation uint64, state TunnelState, message string, attempt uint32) {
	localURL := fmt.Sprintf("http://127.0.0.1:%d", p.forward.localPort)
	localPort := p.forward.localPort
	payload := TunnelStatus{
		ProfileID: p.profileID,
		Status:    state,
		LocalURL:  &localURL,
		LocalPort: &localPort,
		Attempt:   attempt,
	}
	if message != "" {
		payload.Error = &message
	}
	log.Printf("SSH tunnel %s status=%s attempt=%d", p.profileID, state, attempt)

	s.mu.Lock()
	if running := s.tunnels[p.profileID]; running != nil && running.generation != generation {
		s.mu.Unlock()
		return
	}
	if state == stateReady {
		s.tunnelForwards[p.profileID] = p.forward
	}
	var previews []*previewForward
	if state == stateFailed || state == stateStopped {
		delete(s.tunnelForwards, p.profileID)
		previews = s.previews[p.profileID]
		delete(s.previews, p.profileID)
	}
	s.statuses[p.profileID] = payload
	s.mu.Unlock()

	reapPreviewForwards(previews)
	s.emit(payload)
}

// previewBlocked explains why a tunnel in this state cannot carry a preview.
func previewBlocked(status TunnelStatus, ok bool) (string, bool) {
	notConnected := "The SSH tunnel is not connected, so Jean cannot preview the remote host's localhost. Reconnect the tunnel and try again."
	if !ok {
		return notConnected, true
	}
	switch status.Status {
	case stateReady:
		return "", false
	case stateReconnecting:
		return "The SSH tunnel is reconnecting, so Jean cannot preview the remote host yet. Try again when the tunnel is ready.", true
	case stateConnecting:
		return "The SSH tunnel is still connecting, so Jean cannot preview the remote host yet.", true
	case stateFailed:
		if status.Error != nil {
			return *status.Error, true
		}
		return "The SSH tunnel failed, so Jean cannot preview the remote host.", true
	case stateStopped:
		return "The SSH tunnel is stopped, so Jean cannot preview the remote host's localhost. Reconnect the tunnel and try again.", true
	}
	return notConnected, true
}

func localBindFailure(port uint16) (string, bool) {
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))))
	if err == nil {
		_ = listener.Close()
		return "", false
	}
	if isAddrInUse(err) {
		return fmt.Sprintf("Port %d is already in use on this computer, so the remote preview forward could not start. Jean left this computer's server untouched. Stop the local process using that port and retry.", port), true
	}
	return fmt.Sprintf("Could not bind 127.0.0.1:%d for the remote preview forward. %v", port, err), true
}

func reapPreviewForwards(previews []*previewForward) {
	for _, preview := range previews {
		preview.child.killAndReap()
	}
}

func previewExitError(child *sshChild, remotePort uint16) string {
	if !child.running() {
		detail := child.finish()
		return previewForwardFailure(classifySSHFailure(detail), detail, remotePort)
	}
	child.killAndReap()
	detail := child.finish()
	if detail == "" {
		return fmt.Sprintf("Could not forward remote port %d. Timed out waiting for the local SSH forward to open.", remotePort)
	}
	return previewForwardFailure(classifySSHFailure(detail), detail, remotePort)
}

func checkHealth(localPort uint16, token string) error {
	err := CheckRemoteReady(fmt.Sprintf("http://127.0.0.1:%d", localPort), token)
	if err == nil {
		return nil
	}
	return errors.New(Redact(err.Error(), token))
}

func chooseLocalPort(preferred uint16) (uint16, error) {
	if preferred > 0 {
		if listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(preferred)))); err == nil {
			_ = listener.Close()
			return preferred, nil
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("Could not allocate a local tunnel port: %v", err)
	}
	defer listener.Close()
	return uint16(listener.Addr().(*net.TCPAddr).Port), nil
}

// sameForward compares a running tunnel's key with a request. A running
// tunnel already owns its local port, so binding that port to "check
// availability" would fail and look like a different tunnel. A request
// without a local port matches any.
func sameForward(runningKey string, spec TunnelSpec) bool {
	running := strings.Split(runningKey, "|")
	wanted := strings.Split(specKey(spec, spec.LocalPort), "|")
	if len(running) != len(wanted) || len(running) < 2 {
		return false
	}
	portIndex := len(running) - 2
	for i := range running {
		if i == portIndex {
			if spec.LocalPort != 0 && running[i] != wanted[i] {
				return false
			}
			continue
		}
		if running[i] != wanted[i] {
			return false
		}
	}
	return true
}

func specKey(spec TunnelSpec, localPort uint16) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s|%d|%d|%s",
		spec.User, spec.Host, spec.SSHPort, spec.IdentityFile,
		spec.RemoteHost, spec.RemotePort, localPort, strings.TrimSpace(spec.HostKeyFingerprint))
}

func validateEndpoint(user, host string, port uint16) (string, string, uint16, error) {
	user, host = strings.TrimSpace(user), strings.TrimSpace(host)
	if err := ValidateSSHUser(user); err != nil {
		return "", "", 0, err
	}
	if err := ValidateHost(host); err != nil {
		return "", "", 0, err
	}
	if port == 0 {
		port = defaultSSHPort
	}
	return user, host, port, nil
}

// resolveEndpoint asks `ssh -G` for the HostName and Port an ssh_config
// alias resolves to. It falls back to the input.
func resolveEndpoint(user, host string, port uint16) (string, uint16) {
	out, err := platform.SilentCommand("ssh", "-G", "-p", strconv.Itoa(int(port)), user+"@"+host).Output()
	if err != nil {
		return host, port
	}
	resolvedHost, resolvedPort := parseSSHG(string(out))
	if resolvedHost != "" && ValidateHost(resolvedHost) == nil {
		host = resolvedHost
	}
	if resolvedPort != 0 {
		port = resolvedPort
	}
	return host, port
}

func scanHostKey(host string, port uint16) (scannedKey, error) {
	cmd := platform.SilentCommand("ssh-keyscan", "-T", "5", "-p", strconv.Itoa(int(port)),
		"-t", "ed25519,ecdsa-sha2-nistp256,rsa", "--", host)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runToExit(cmd); err != nil {
		return scannedKey{}, errors.New(spawnError(err))
	}
	if parsed, ok := parseKeyscan(stdout.String()); ok {
		return parsed, nil
	}
	// Some ssh-keyscan builds (Windows OpenSSH) offer KEX methods they cannot
	// complete, e.g. sntrup761x25519-sha512. The ssh client negotiates correctly.
	if parsed, ok := probeHostKey(host, port); ok {
		return parsed, nil
	}
	if detail := sanitizeDetail(stderr.String()); detail != "" {
		return scannedKey{}, fmt.Errorf("Could not read an SSH host key for %s:%d. %s", host, port, detail)
	}
	return scannedKey{}, fmt.Errorf("Could not read an SSH host key for %s:%d.", host, port)
}

// probeHostKey reads the host key with the ssh client: it records the key in
// a throwaway known_hosts file during key exchange, before authentication
// fails.
func probeHostKey(host string, port uint16) (scannedKey, bool) {
	dir, err := os.MkdirTemp("", fmt.Sprintf("jean-hostkey-%d-", os.Getpid()))
	if err != nil {
		return scannedKey{}, false
	}
	defer os.RemoveAll(dir)
	knownHosts := filepath.Join(dir, "known_hosts")
	cmd := platform.SilentCommand("ssh",
		"-F", "none", "-T", "-p", strconv.Itoa(int(port)),
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "HashKnownHosts=no",
		"-o", "UserKnownHostsFile="+sshConfigPath(knownHosts),
		"-o", "GlobalKnownHostsFile="+nullKnownHostsFile(),
		"-o", "HostKeyAlgorithms=ssh-ed25519,ecdsa-sha2-nistp256,rsa-sha2-512,rsa-sha2-256,ssh-rsa",
		"-o", "PreferredAuthentications=publickey",
		"-o", "IdentitiesOnly=yes",
		"-o", "IdentityAgent=none",
		"-o", "IdentityFile=none",
		"-l", "jean-hostkey-probe", "--", host, "exit")
	if err := runToExit(cmd); err != nil {
		return scannedKey{}, false
	}
	text, err := os.ReadFile(knownHosts)
	if err != nil {
		return scannedKey{}, false
	}
	return parseKeyscan(string(text))
}

// StartInput is the start_ssh_tunnel argument object.
type StartInput struct {
	ProfileID          string  `json:"profileId"`
	User               string  `json:"user"`
	Host               string  `json:"host"`
	SSHPort            *uint16 `json:"sshPort"`
	IdentityFile       *string `json:"identityFile"`
	RemoteHost         *string `json:"remoteHost"`
	RemotePort         *uint16 `json:"remotePort"`
	LocalPort          *uint16 `json:"localPort"`
	HostKeyFingerprint string  `json:"hostKeyFingerprint"`
}

// NormalizeSpec applies defaults and checks the identity file.
func NormalizeSpec(input StartInput) (TunnelSpec, error) {
	identity, err := identityFilePath(input.IdentityFile)
	if err != nil {
		return TunnelSpec{}, err
	}
	remoteHost := defaultRemoteHost
	if input.RemoteHost != nil && strings.TrimSpace(*input.RemoteHost) != "" {
		remoteHost = strings.TrimSpace(*input.RemoteHost)
	}
	return TunnelSpec{
		ProfileID:          input.ProfileID,
		User:               input.User,
		Host:               input.Host,
		SSHPort:            deref(input.SSHPort, defaultSSHPort),
		IdentityFile:       identity,
		RemoteHost:         remoteHost,
		RemotePort:         deref(input.RemotePort, defaultRemotePort),
		LocalPort:          deref(input.LocalPort, 0),
		HostKeyFingerprint: input.HostKeyFingerprint,
	}, nil
}

// runToExit runs cmd and fails only when it could not start or be waited
// for. A non-zero exit is in cmd.ProcessState.
func runToExit(cmd *exec.Cmd) error {
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err == nil || errors.As(err, &exitErr) || errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

func deref[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}
