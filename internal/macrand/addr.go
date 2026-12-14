package macrand

import (
	"context"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const dbusTimeout = 2 * time.Second

// systemPermanentHWAddr reads NetworkManager's permanent hardware address over
// D-Bus. nmcli 1.58 exposes only GENERAL.HWADDR (the live address) for
// devices, so the profile and status would otherwise report the clone as if it
// were the burned-in address. The call is read-only and best-effort: an
// unreachable bus or an unsupported property yields an empty string, never an
// error.
func systemPermanentHWAddr(ctx context.Context, device string, kind Kind, dbusPath string) string {
	if dbusPath == "" || device == "" || !strings.HasPrefix(dbusPath, "/org/freedesktop/NetworkManager/Devices/") {
		return ""
	}
	var iface string
	switch kind {
	case KindWiFi:
		iface = "org.freedesktop.NetworkManager.Device.Wireless"
	case KindEthernet:
		iface = "org.freedesktop.NetworkManager.Device.Wired"
	default:
		return ""
	}

	conn, err := dbus.SystemBus()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, dbusTimeout)
	defer cancel()

	obj := conn.Object("org.freedesktop.NetworkManager", dbus.ObjectPath(dbusPath))
	var variant dbus.Variant
	if err := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, iface, "PermHwAddress").Store(&variant); err != nil {
		return ""
	}
	value, ok := variant.Value().(string)
	if !ok {
		return ""
	}
	return normalizeMAC(value)
}
