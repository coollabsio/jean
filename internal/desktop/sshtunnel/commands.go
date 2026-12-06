package sshtunnel

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/core"
)

const statusEvent = "ssh-tunnel:status"

var (
	supervisorMu sync.Mutex
	supervisor   *Supervisor
)

// For returns the app's supervisor, created on first use under
// <data dir>/ssh-tunnel, the directory earlier Jean versions used, so their
// tokens and pinned host keys still load.
func For(rt *core.Runtime) *Supervisor {
	supervisorMu.Lock()
	defer supervisorMu.Unlock()
	if supervisor == nil {
		dir := filepath.Join(rt.DataDir, "ssh-tunnel")
		supervisor = newSupervisor(dir, "ssh", newSecretStore(dir),
			func(status TunnelStatus) { _ = rt.Emit(statusEvent, status) },
			productionTiming())
	}
	return supervisor
}

// StartTunnelAndWait is used by install-via-SSH after the server is
// provisioned loopback-only.
func StartTunnelAndWait(rt *core.Runtime, spec TunnelSpec) (TunnelStatus, error) {
	return For(rt).StartAndWaitReady(spec, 60*time.Second)
}

func shutdown() {
	supervisorMu.Lock()
	s := supervisor
	supervisorMu.Unlock()
	if s != nil {
		s.Shutdown()
	}
}

type endpointArgs struct {
	User               string  `json:"user"`
	Host               string  `json:"host"`
	SSHPort            *uint16 `json:"sshPort"`
	IdentityFile       *string `json:"identityFile"`
	HostKeyFingerprint string  `json:"hostKeyFingerprint"`
}

type profileArgs struct {
	ProfileID string `json:"profileId"`
}

func init() {
	mygo.App.OnQuit(shutdown)

	core.CommandLocal("preview_ssh_host_key", func(_ context.Context, rt *core.Runtime, a endpointArgs) (HostKeyPreview, error) {
		return For(rt).Preview(a.User, a.Host, deref(a.SSHPort, defaultSSHPort))
	})
	core.CommandLocal("trust_ssh_host_key", func(_ context.Context, rt *core.Runtime, a TrustHostKeyInput) (any, error) {
		return nil, For(rt).Trust(a)
	})
	core.CommandLocal("test_ssh_tunnel_auth", func(_ context.Context, rt *core.Runtime, a endpointArgs) (string, error) {
		return For(rt).TestAuth(a.User, a.Host, deref(a.SSHPort, defaultSSHPort), a.IdentityFile, a.HostKeyFingerprint)
	})
	core.CommandLocal("start_ssh_tunnel", func(_ context.Context, rt *core.Runtime, a StartInput) (TunnelStatus, error) {
		spec, err := NormalizeSpec(a)
		if err != nil {
			return TunnelStatus{}, err
		}
		s := For(rt)
		if err := s.Start(spec); err != nil {
			return TunnelStatus{}, err
		}
		if status, ok := s.status(spec.ProfileID); ok {
			return status, nil
		}
		return TunnelStatus{ProfileID: spec.ProfileID, Status: stateConnecting}, nil
	})
	core.CommandLocal("stop_ssh_tunnel", func(_ context.Context, rt *core.Runtime, a profileArgs) (any, error) {
		For(rt).Stop(a.ProfileID)
		return nil, nil
	})
	core.CommandLocal("list_ssh_tunnel_status", func(_ context.Context, rt *core.Runtime, _ struct{}) ([]TunnelStatus, error) {
		return For(rt).ListStatus(), nil
	})
	core.CommandLocal("store_ssh_profile_secret", func(_ context.Context, rt *core.Runtime, a struct {
		ProfileID string `json:"profileId"`
		Token     string `json:"token"`
	}) (any, error) {
		return nil, For(rt).StoreSecret(a.ProfileID, a.Token)
	})
	core.CommandLocal("delete_ssh_profile_secret", func(_ context.Context, rt *core.Runtime, a profileArgs) (any, error) {
		return nil, For(rt).DeleteSecret(a.ProfileID)
	})
	core.CommandLocal("load_ssh_profile_secrets", func(_ context.Context, rt *core.Runtime, a struct {
		ProfileIDs []string `json:"profileIds"`
	}) ([]LoadedSSHSecret, error) {
		return For(rt).LoadSecrets(a.ProfileIDs)
	})
	core.CommandLocal("ensure_ssh_preview_forward", func(_ context.Context, rt *core.Runtime, a struct {
		ProfileID  string `json:"profileId"`
		RemotePort uint16 `json:"remotePort"`
	}) (PreviewForwardPayload, error) {
		return For(rt).EnsurePreviewForward(a.ProfileID, a.RemotePort)
	})
	core.CommandLocal("release_ssh_preview_forwards", func(_ context.Context, rt *core.Runtime, a struct {
		KeepProfileID *string `json:"keepProfileId"`
	}) (any, error) {
		if a.KeepProfileID != nil {
			if err := validateProfileID(*a.KeepProfileID); err != nil {
				return nil, err
			}
		}
		For(rt).ReleasePreviewForwards(a.KeepProfileID)
		return nil, nil
	})
}
