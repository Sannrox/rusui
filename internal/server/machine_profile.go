package server

import (
	"errors"

	"github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/store"
)

// errMachineProfile answers the workspace, file, export, upload, diff,
// preview, port-forward, and terminal surfaces for a machine environment.
// They read a host path or the container runtime; a machine has neither,
// and routing them over the backend's exec stream is later work (ADR 0094).
var errMachineProfile = errors.New("not available on the machine isolation profile")

func machineRefused(envRow *store.Environment) bool {
	return envRow != nil && envRow.Driver == env.KindMachine
}
