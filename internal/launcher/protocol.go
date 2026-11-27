// Package launcher defines the private pipe protocol for the Windows tray launcher.
package launcher

const PipeFlag = "launcher-pipe"

type Ready struct {
	Origin string `json:"origin"`
}
