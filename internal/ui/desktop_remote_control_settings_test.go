package desktopui

import (
	"testing"

	"github.com/egoist/mygo/plugins/permissionflow"
)

func TestRemoteControlAccessibilityStatus(t *testing.T) {
	for _, tc := range []struct {
		name           string
		active, probe  permissionflow.Status
		check, restart bool
	}{
		{"trusted service, denied helper", permissionflow.Granted, permissionflow.Denied, false, false},
		{"trusted service", permissionflow.Granted, permissionflow.Granted, false, false},
		{"service check unavailable", permissionflow.Unknown, permissionflow.Granted, false, false},
		{"grant pending in the service", permissionflow.Denied, permissionflow.Granted, true, true},
		{"grant not yet observed", permissionflow.NotDetermined, permissionflow.Granted, true, true},
		{"permission revoked", permissionflow.Denied, permissionflow.Denied, true, false},
		{"helper unavailable", permissionflow.Denied, permissionflow.Unknown, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checked := false
			restart := needsAccessibilityRestart(tc.active, func() permissionflow.Status {
				checked = true
				return tc.probe
			})
			if checked != tc.check || restart != tc.restart {
				t.Fatalf("probe called = %t, restart required = %t, want %t, %t", checked, restart, tc.check, tc.restart)
			}
		})
	}
}
