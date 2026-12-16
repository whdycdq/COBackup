package android

import (
	"context"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cobackup/daemon/internal/model"
)

var (
	reSSIDQuoted = regexp.MustCompile(`SSID:\s*"([^"]+)"`)
	reSSIDPlain  = regexp.MustCompile(`mWifiInfo\s+SSID:\s*([^,\r\n]+)`)
	reWifiConn   = regexp.MustCompile(`(?i)Wifi is connected to\s+"([^"]+)"`)
	reVPNPkg     = regexp.MustCompile(`(?i)(?:VpnInfo|mPackage|packageName)[=:\s]+([a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)+)`)
)

// GetDeviceStatus collects Wi-Fi, SSID, battery, charging, CE unlock, and active VPN status.
func GetDeviceStatus(ctx context.Context, userID int) model.DeviceStatus {
	st := model.DeviceStatus{
		CEUnlocked: IsCEUnlocked(ctx, userID),
	}
	st.WifiConnected, st.WifiSSID = GetWifiStatus(ctx)
	st.Charging, st.BatteryLevel = GetBatteryStatus(ctx)
	st.ActiveVPN, st.ActiveVPNPkg = DetectActiveVPN(ctx)
	return st
}

// GetWifiStatus checks whether Wi-Fi is currently connected and attempts to extract its SSID.
func GetWifiStatus(ctx context.Context) (bool, string) {
	// 1. Modern Android: `cmd wifi status`
	out, _, err := RunOutput(ctx, 4*time.Second, false, "cmd", "wifi", "status")
	if err == nil && out != "" {
		if m := reWifiConn.FindStringSubmatch(out); len(m) > 1 {
			ssid := strings.Trim(m[1], "\"")
			if ssid != "<unknown ssid>" {
				return true, ssid
			}
			return true, ""
		}
		if strings.Contains(out, "Wifi is connected") {
			if m := reSSIDQuoted.FindStringSubmatch(out); len(m) > 1 && m[1] != "<unknown ssid>" {
				return true, m[1]
			}
			return true, ""
		}
		if strings.Contains(out, "Wifi is not connected") || strings.Contains(out, "Wifi is disabled") {
			return false, ""
		}
	}

	// 2. Fallback: `dumpsys wifi`
	out, _, err = RunOutput(ctx, 5*time.Second, false, "dumpsys", "wifi")
	if err == nil && out != "" {
		connected := strings.Contains(out, "mNetworkInfo") && strings.Contains(out, "state: CONNECTED/CONNECTED")
		if connected {
			if m := reSSIDQuoted.FindStringSubmatch(out); len(m) > 1 && m[1] != "<unknown ssid>" {
				return true, m[1]
			}
			if m := reSSIDPlain.FindStringSubmatch(out); len(m) > 1 {
				s := strings.Trim(strings.TrimSpace(m[1]), "\"")
				if s != "" && s != "<unknown ssid>" && s != "<none>" {
					return true, s
				}
			}
			return true, ""
		}
	}

	// 3. Last resort: check wlan0 has an IPv4 address
	ipOut, _, err := RunOutput(ctx, 3*time.Second, true, "ip", "-4", "addr", "show", "wlan0")
	if err == nil && strings.Contains(ipOut, "inet ") {
		return true, ""
	}
	return false, ""
}

// GetBatteryStatus returns (isCharging, percentage 0..100).
func GetBatteryStatus(ctx context.Context) (bool, int) {
	// Fast sysfs path
	capBytes, err1 := os.ReadFile("/sys/class/power_supply/battery/capacity")
	statBytes, err2 := os.ReadFile("/sys/class/power_supply/battery/status")
	if err1 == nil && err2 == nil {
		lvl, err := strconv.Atoi(strings.TrimSpace(string(capBytes)))
		if err == nil {
			st := strings.ToLower(strings.TrimSpace(string(statBytes)))
			charging := st == "charging" || st == "full"
			return charging, lvl
		}
	}

	// Fallback: `dumpsys battery`
	out, _, err := RunOutput(ctx, 4*time.Second, false, "dumpsys", "battery")
	if err != nil {
		return false, 100
	}
	charging := false
	level := 100
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "AC powered: true"),
			strings.HasPrefix(line, "USB powered: true"),
			strings.HasPrefix(line, "Wireless powered: true"):
			charging = true
		case strings.HasPrefix(line, "level:"):
			if v, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "level:"))); err == nil {
				level = v
			}
		}
	}
	return charging, level
}

// DetectActiveVPN checks if an active tun/ppp interface exists and resolves the owning VPN package.
// We MUST NOT force-stop the active VPN app during backup so network uploads aren't severed.
func DetectActiveVPN(ctx context.Context) (bool, string) {
	out, _, err := RunOutput(ctx, 3*time.Second, true, "ip", "-o", "link", "show", "up")
	if err != nil {
		return false, ""
	}
	hasTun := false
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		ifName := strings.TrimSuffix(fields[1], ":")
		if strings.HasPrefix(ifName, "tun") || strings.HasPrefix(ifName, "ppp") {
			hasTun = true
			break
		}
	}
	if !hasTun {
		return false, ""
	}

	// Resolve owning VPN package via dumpsys connectivity / vpn_management
	for _, svc := range []string{"vpn_management", "connectivity"} {
		dout, _, err := RunOutput(ctx, 4*time.Second, false, "dumpsys", svc)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(dout, "\n") {
			lower := strings.ToLower(line)
			if strings.Contains(lower, "vpn") || strings.Contains(lower, "mpackage") {
				if m := reVPNPkg.FindStringSubmatch(line); len(m) > 1 {
					pkg := m[1]
					if pkg != "android" && pkg != "com.android.vpndialogs" {
						return true, pkg
					}
				}
			}
		}
	}
	return true, ""
}
