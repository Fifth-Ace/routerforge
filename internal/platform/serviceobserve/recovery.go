package serviceobserve

import "strings"

// Recovery is deliberately narrower than manual service actions. Only known
// integration binaries with exact process identity can be observed here.
func RecoveryIntegration(id string) string {
	switch id {
	case "S51nfqws2":
		return "nfqws2"
	case "S99adguardhome", "S99AdGuardHome":
		return "adguard-home"
	}
	return ""
}
func RecoveryPlatform(goos, arch, version string) bool {
	return goos == "linux" && arch == "arm64" && strings.HasPrefix(version, "1~dev.r")
}

const RecoveryPath = "/v1/automation-recovery"

type RecoveryObservation struct {
	ID     string `json:"id"`
	State  string `json:"state"` // running, stopped, unknown
	Pin    string `json:"pin,omitempty"`
	Reason string `json:"reason,omitempty"`
}
type RecoveryRequest struct {
	ID        string `json:"id"`
	ConfirmID string `json:"confirm_id"`
	Pin       string `json:"pin"`
}

func RecoveryPinOK(pin string) bool {
	if len(pin) != 64 {
		return false
	}
	for _, c := range pin {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
