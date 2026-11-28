package architecture

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// 真实 Go 依赖图同时检查包可见性，避免目录迁移后保留业务反向依赖。
func TestPublicDependencyBoundary(t *testing.T) {
	for _, name := range []string{"entity", "notification", "notification/rpc", "discovery", "discovery/etcd", "actor", "admission", "auth", "session", "dispatch", "persistence", "ownership", "gamedata", "modeldata", "player", "server", "wire", "transport"} {
		cmd := exec.Command("go", "list", "-json", "game.local/server/"+name)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("public package %s: %v\n%s", name, err, out)
		}
		var pkg struct{ Deps []string }
		if err := json.Unmarshal(out, &pkg); err != nil {
			t.Fatal(err)
		}
		for _, dep := range pkg.Deps {
			if strings.HasPrefix(dep, "example.local/") || strings.HasPrefix(dep, "game.local/server/internal/game") || dep == "game.local/server/gen/models" || dep == "game.local/server/gen/tables" {
				t.Errorf("%s depends on business %s", name, dep)
			}
		}
	}
}
