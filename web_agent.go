//go:build agent

package nightshift

import (
	"errors"
	"io/fs"
)

// WebDist is unavailable in agent-only builds (compiled with -tags agent).
func WebDist() (fs.FS, error) {
	return nil, errors.New("SPA assets are not embedded in the agent binary")
}
