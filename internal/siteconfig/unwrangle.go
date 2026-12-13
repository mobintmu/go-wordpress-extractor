package siteconfig

const EngineUnwrangle = "unwrangle"

// UnwranglePlatform returns the product-detail platform for an exact, supported host.
func UnwranglePlatform(host string) string {
	switch NormalizeHost(host) {
	case "fergusonhome.com", "www.fergusonhome.com":
		return "fergusonhome_detail"
	default:
		return ""
	}
}
