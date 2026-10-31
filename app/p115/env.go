package p115

const (
	// 115 上传/秒传初始化版本。115 对伪版本会返回 405，更新时只改这里。
	uploadAppVersion = "36.2.28"
)

var LoginDeviceVersions = map[string]string{
	"alipaymini": "4.0.75",
	"android":    "37.2.5",
	"harmony":    "37.1.1",
	"ios":        "38.0.2",
	"ipad":       "38.0.2",
	"os_linux":   "2.0.10.2",
	"os_mac":     "36.2.6",
	"os_windows": "36.0.63",
}

func LoginDeviceVersion(device string) string {
	device = NormalizeLoginDevice(device)
	return LoginDeviceVersions[device]
}

func loginDeviceUserAgent(device string) string {
	version := LoginDeviceVersion(device)
	if version == "" {
		return ""
	}
	switch NormalizeLoginDevice(device) {
	case "android":
		return "android-115-" + version
	case "ios":
		return "UPhone/" + version
	case "ipad":
		return "UPad/" + version
	default:
		return ""
	}
}
