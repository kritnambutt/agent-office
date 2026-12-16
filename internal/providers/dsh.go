package providers

import "github.com/kritnambutt/agent-office/internal/dsh"

type dshSetup struct{ dataDir, profile string }

// DeepSeek Harness: no terminal and no hooks. The office holds an ACP connection to it and draws
// its updates into the worker's terminal itself (internal/dsh). Prompts and resuming go over ACP,
// so its command line takes neither.
var dshAdapter = register(&Adapter{
	ID:        "dsh",
	Transport: "acp",
	Prepare: func(f Floor) any {
		profile := f.DshProfile
		if profile == "" {
			profile = dsh.ProfileDefault
		}
		return dshSetup{f.DataDir, profile}
	},
	Launch: func(l Launch) (Plan, error) {
		setup, _ := l.Setup.(dshSetup)
		patch, err := dsh.WritePatch(setup.dataDir)
		if err != nil {
			return Plan{}, err
		}
		return Plan{
			Args: dsh.Args(setup.profile, []string{patch}, l.Args),
			Env:  map[string]string{"AGENT_OFFICE_DSH_PROFILE": setup.profile},
		}, nil
	},
	PersistUsage: true,
})
