package approval

import "testing"

func TestReadOnlyOnlineCommand(t *testing.T) {
	allowed := []string{
		"git status",
		"curl -s https://api.example.com/health",
		"curl -I -X HEAD https://api.example.com/health",
		"curl -s https://api.example.com/metrics | jq .ok",
		"dig +short example.com",
		"nslookup example.com",
		"gh -R owner/repo pr view 12",
		"wget -qO- https://api.example.com/status",
		"wget --spider https://api.example.com/status",
	}
	for _, cmd := range allowed {
		if !ReadOnlyOnlineCommand(cmd) {
			t.Fatalf("ReadOnlyOnlineCommand(%q) = false, want true", cmd)
		}
	}

	denied := []string{
		"",
		"curl -X POST https://api.example.com/deploy",
		"curl -d '{\"a\":1}' https://api.example.com/orders",
		"curl -o /tmp/out.json https://api.example.com/health",
		"curl -s https://api.example.com/health > /tmp/out.json",
		"wget https://api.example.com/archive.tar.gz",
		"ssh prod-us 'ls'",
		"kubectl get pods",
		"git push origin main",
		"rm -rf /tmp/foo",
		"sudo curl -s https://api.example.com/health",
	}
	for _, cmd := range denied {
		if ReadOnlyOnlineCommand(cmd) {
			t.Fatalf("ReadOnlyOnlineCommand(%q) = true, want false", cmd)
		}
	}
}
