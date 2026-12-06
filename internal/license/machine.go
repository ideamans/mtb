package license

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
)

var (
	ioregUUID = regexp.MustCompile(`"IOPlatformUUID"\s*=\s*"([^"]+)"`)
	regGUID   = regexp.MustCompile(`MachineGuid\s+REG_SZ\s+(\S+)`)
)

// OSMachineID は OS の識別子を読みます（macOS: IOPlatformUUID・Linux: machine-id・Windows: MachineGuid）。
// 取れなければ空を返します（一部のコンテナ）。値そのものは MachineFingerprint に通してから使うこと。
func OSMachineID() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if err != nil {
			return "", err
		}
		if m := ioregUUID.FindSubmatch(out); m != nil {
			return string(m[1]), nil
		}
		return "", nil
	case "windows":
		out, err := exec.Command("reg", "query", `HKLM\SOFTWARE\Microsoft\Cryptography`, "/v", "MachineGuid").Output()
		if err != nil {
			return "", err
		}
		if m := regGUID.FindSubmatch(out); m != nil {
			return string(m[1]), nil
		}
		return "", nil
	default:
		for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
			if b, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(b)) != "" {
				return strings.TrimSpace(string(b)), nil
			}
		}
		return "", nil
	}
}
