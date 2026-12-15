// Package removed refuses the settings of features that have been removed
// from Backbar, so that a server still configured for one learns of it at
// start rather than running an app that silently ignores the setting.
package removed

import (
	"fmt"
	"os"
)

// TeamSettings are the settings that only an app with teams read. Teams
// have been removed from Backbar.
var TeamSettings = []string{"GATEWAY_SENDS_TEAM", "GATEWAY_SENDS_TENANT", "KIT_TEAM_TOKEN", "KIT_TENANT_TOKEN", "KIT_TEAM_MAX"}

// Check refuses a server that still sets one of TeamSettings to anything
// but the empty string.
func Check() error {
	for _, name := range TeamSettings {
		if os.Getenv(name) != "" {
			return fmt.Errorf("%s is set, but teams have been removed from Backbar, so the app does not start. Remove %s from the app's settings on the server, and run a separate copy of the app for each group that needs its own records", name, name)
		}
	}
	return nil
}
