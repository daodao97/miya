package remote

import (
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"tailscale.com/tailcfg"

	"miya/internal/fsutil"
)

const (
	customDERPRegionID   = 900
	customDERPRegionCode = "custom"
	customDERPRegionName = "Custom DERP"
	customDERPEnvVar     = "MIYA_DERP_URL"
)

// CustomDERP configures a self-hosted low-latency DERP relay (for example a
// domestic VPS running derper) while keeping the desktop's WireGuard identity
// and preshared key intact.
type CustomDERP struct {
	URL        string `json:"url,omitempty"`
	HostName   string `json:"hostName,omitempty"`
	DERPPort   int    `json:"derpPort,omitempty"`
	STUNPort   int    `json:"stunPort,omitempty"` // 0 = default 3478, -1 = disabled
	CertSHA256 string `json:"certSha256,omitempty"`
	IPv4       string `json:"ipv4,omitempty"`
	IPv6       string `json:"ipv6,omitempty"`
}

func customDERPPath(dir string) string { return filepath.Join(dir, "remote", "derp.json") }

// ParseCustomDERP parses either a URL (such as
// "https://derp.example.com:8443?stun=3478" or
// "https://203.0.113.10:8443?certSha256=<hex>&stun=3478") or a CustomDERP
// struct into a validated tailcfg.DERPRegion.
func ParseCustomDERP(cfg CustomDERP) (*tailcfg.DERPRegion, error) {
	if raw := strings.TrimSpace(cfg.URL); raw != "" {
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, errors.New("remote: custom DERP URL must use https://host[:port]")
		}
		host := u.Hostname()
		if host == "" {
			return nil, errors.New("remote: missing custom DERP host")
		}
		cfg.HostName = host
		if portStr := u.Port(); portStr != "" {
			p, err := strconv.Atoi(portStr)
			if err != nil || p <= 0 || p > 65535 {
				return nil, errors.New("remote: invalid custom DERP port")
			}
			cfg.DERPPort = p
		}
		q := u.Query()
		if stunStr := q.Get("stun"); stunStr != "" {
			if strings.EqualFold(stunStr, "off") || stunStr == "-1" || stunStr == "0" {
				cfg.STUNPort = -1
			} else {
				sp, err := strconv.Atoi(stunStr)
				if err != nil || sp <= 0 || sp > 65535 {
					return nil, errors.New("remote: invalid custom DERP STUN port")
				}
				cfg.STUNPort = sp
			}
		}
		if cert := q.Get("certSha256"); cert != "" && cfg.CertSHA256 == "" {
			cfg.CertSHA256 = cert
		}
		if v4 := q.Get("ipv4"); v4 != "" && cfg.IPv4 == "" {
			cfg.IPv4 = v4
		}
		if v6 := q.Get("ipv6"); v6 != "" && cfg.IPv6 == "" {
			cfg.IPv6 = v6
		}
	}

	host := strings.TrimSpace(cfg.HostName)
	if host == "" {
		return nil, errors.New("remote: missing custom DERP hostName")
	}
	if cfg.DERPPort < 0 || cfg.DERPPort > 65535 {
		return nil, errors.New("remote: invalid custom DERP port")
	}
	if cfg.STUNPort < -1 || cfg.STUNPort > 65535 {
		return nil, errors.New("remote: invalid custom DERP STUN port")
	}

	node := &tailcfg.DERPNode{
		Name:     "900a",
		RegionID: customDERPRegionID,
		HostName: host,
		DERPPort: cfg.DERPPort,
		STUNPort: cfg.STUNPort,
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is4() && cfg.IPv4 == "" {
			cfg.IPv4 = ip.String()
		} else if ip.Is6() && cfg.IPv6 == "" {
			cfg.IPv6 = ip.String()
		}
	}
	if v4 := strings.TrimSpace(cfg.IPv4); v4 != "" {
		ip, err := netip.ParseAddr(v4)
		if err != nil || !ip.Is4() {
			return nil, errors.New("remote: custom DERP ipv4 is not a valid IPv4 address")
		}
		node.IPv4 = ip.String()
	}
	if v6 := strings.TrimSpace(cfg.IPv6); v6 != "" {
		ip, err := netip.ParseAddr(v6)
		if err != nil || !ip.Is6() {
			return nil, errors.New("remote: custom DERP ipv6 is not a valid IPv6 address")
		}
		node.IPv6 = ip.String()
	}
	if cert := strings.TrimSpace(cfg.CertSHA256); cert != "" {
		cert = strings.TrimPrefix(strings.ToLower(cert), "sha256-raw:")
		cert = strings.ReplaceAll(cert, ":", "")
		if !validAttachmentID(cert, 32) {
			return nil, errors.New("remote: custom DERP certSha256 must be 64 hex characters")
		}
		node.CertName = "sha256-raw:" + cert
	}

	return &tailcfg.DERPRegion{
		RegionID:        customDERPRegionID,
		RegionCode:      customDERPRegionCode,
		RegionName:      customDERPRegionName,
		NoMeasureNoHome: false,
		Nodes:           []*tailcfg.DERPNode{node},
	}, nil
}

// LoadCustomDERP loads a configured custom DERP region from MIYA_DERP_URL or
// <stateDir>/remote/derp.json. It returns (nil, nil) when none is configured.
func LoadCustomDERP(stateDir string) (*tailcfg.DERPRegion, error) {
	if envURL := strings.TrimSpace(os.Getenv(customDERPEnvVar)); envURL != "" {
		return ParseCustomDERP(CustomDERP{URL: envURL})
	}
	if stateDir == "" {
		return nil, nil
	}
	data, err := os.ReadFile(customDERPPath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg CustomDERP
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, errors.New("remote: invalid derp.json configuration")
	}
	if strings.TrimSpace(cfg.URL) == "" && strings.TrimSpace(cfg.HostName) == "" {
		return nil, nil
	}
	return ParseCustomDERP(cfg)
}

// SaveCustomDERP persists or clears (when cfg has empty URL and HostName) the
// desktop's custom DERP configuration in <stateDir>/remote/derp.json.
func SaveCustomDERP(stateDir string, cfg CustomDERP) error {
	if stateDir == "" {
		return errors.New("remote: missing state directory")
	}
	path := customDERPPath(stateDir)
	if strings.TrimSpace(cfg.URL) == "" && strings.TrimSpace(cfg.HostName) == "" {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if _, err := ParseCustomDERP(cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WritePrivateFile(path, data)
}

func sameDERPRegion(a, b *tailcfg.DERPRegion) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.RegionID != b.RegionID || len(a.Nodes) != len(b.Nodes) {
		return false
	}
	for i := range a.Nodes {
		na, nb := a.Nodes[i], b.Nodes[i]
		if na.HostName != nb.HostName || na.DERPPort != nb.DERPPort || na.STUNPort != nb.STUNPort ||
			na.CertName != nb.CertName || na.IPv4 != nb.IPv4 || na.IPv6 != nb.IPv6 {
			return false
		}
	}
	return true
}

func formatRelayHostPort(host string, port int) string {
	if port > 0 && port != 443 {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() {
		return "[" + host + "]"
	}
	return host
}
