package push

import (
	"context"
	"errors"
	"sync"

	"github.com/coollabsio/jean/internal/core"
)

func init() {
	core.CommandRequired("register_push_device", []string{"installation_id", "device"}, registerPushDevice)
	core.CommandRequired("unregister_push_device", []string{"installation_id"}, unregisterPushDevice)
	core.CommandRequired("set_push_presence", []string{"installation_id", "active"}, setPushPresence)
	core.Command("report_desktop_activity", func(_ context.Context, rt *core.Runtime, _ struct{}) (*struct{}, error) {
		serviceFor(rt).reportDesktopActivity()
		return nil, nil
	})
	core.OnStart(start)
	core.OnStop(stop)
}

var (
	servicesMu sync.Mutex
	services   = map[*core.Runtime]*service{}
	stopFn     func()
)

// serviceFor returns the runtime's service, creating it on first use.
func serviceFor(rt *core.Runtime) *service {
	servicesMu.Lock()
	defer servicesMu.Unlock()
	s := services[rt]
	if s == nil {
		s = newService(rt.DataDir, relayURLFromEnv(), sessionLookup(rt))
		services[rt] = s
	}
	return s
}

// start subscribes to the runtime's events and starts the sender.
func start(rt *core.Runtime) {
	s := serviceFor(rt)
	ctx, cancel := context.WithCancel(context.Background())
	unsubscribe := rt.Subscribe(s.onEvent)
	go s.run(ctx)
	servicesMu.Lock()
	stopFn = func() {
		unsubscribe()
		cancel()
	}
	servicesMu.Unlock()
}

func stop(*core.Runtime) {
	servicesMu.Lock()
	fn := stopFn
	stopFn = nil
	servicesMu.Unlock()
	if fn != nil {
		fn()
	}
}

type registerArgs struct {
	InstallationID string   `json:"installationId"`
	Device         string   `json:"device"`
	Label          string   `json:"label"`
	ServerRef      string   `json:"serverRef"`
	HideContent    bool     `json:"hideContent"`
	MutedKinds     []string `json:"mutedKinds"`
	AwayMinutes    int      `json:"awayMinutes"`
}

func registerPushDevice(_ context.Context, rt *core.Runtime, a registerArgs) (*struct{}, error) {
	return nil, serviceFor(rt).register(Device{
		InstallationID: a.InstallationID, Device: a.Device, Label: a.Label,
		ServerRef: a.ServerRef, HideContent: a.HideContent, MutedKinds: a.MutedKinds,
		AwayMinutes: a.AwayMinutes,
	})
}

type unregisterArgs struct {
	InstallationID string `json:"installationId"`
}

func unregisterPushDevice(_ context.Context, rt *core.Runtime, a unregisterArgs) (*struct{}, error) {
	if err := validateInstallationID(a.InstallationID); err != nil {
		return nil, err
	}
	return nil, serviceFor(rt).unregister(a.InstallationID)
}

type presenceArgs struct {
	InstallationID string `json:"installationId"`
	Active         bool   `json:"active"`
}

func setPushPresence(_ context.Context, rt *core.Runtime, a presenceArgs) (*struct{}, error) {
	if err := validateInstallationID(a.InstallationID); err != nil {
		return nil, err
	}
	serviceFor(rt).setPresence(a.InstallationID, a.Active)
	return nil, nil
}

func validateInstallationID(id string) error {
	if id == "" || len(id) > 128 {
		return errors.New("installationId must be 1 to 128 characters")
	}
	return nil
}
