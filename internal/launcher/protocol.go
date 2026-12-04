// Package launcher defines the private pipe protocol for the Windows tray launcher.
package launcher

const (
	PipeFlag       = "launcher-pipe"
	UpdateExitCode = 42
)

type Ready struct {
	Type    string `json:"type,omitempty"`
	Origin  string `json:"origin,omitempty"`
	State   string `json:"state,omitempty"`
	Version string `json:"version,omitempty"`
	Ready   bool   `json:"ready,omitempty"`
	Locale  string `json:"locale,omitempty"`
}

type Command struct {
	Action string `json:"action"`
}
