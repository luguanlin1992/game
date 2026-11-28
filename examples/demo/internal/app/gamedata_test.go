package app

import (
	"context"
	"encoding/json"
	frameworkv1 "game.local/server/gen/framework/v1"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	gamev1 "example.local/demo/gen/client/v1"
	generated "example.local/demo/gen/tables"
	"game.local/server/auth"
	"game.local/server/gamedata"
	"google.golang.org/protobuf/proto"
)

func TestConfigurationReloadThroughTCP(t *testing.T) {
	cfg := settings(t)
	cfg.GameDataFile = filepath.Join(t.TempDir(), "game.json")
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(cfg.GameDataFile, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(generated.Default())
	a, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = a.Shutdown(ctx)
	}()
	conn, err := net.Dial("tcp", a.TCPAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	signer, _ := auth.New([]byte(cfg.AuthKey), cfg.RealmID)
	token, _ := signer.Sign(42, time.Now(), time.Minute)
	if res := exchange(t, conn, 1, uint32(gamev1.Command_COMMAND_LOGIN), &frameworkv1.LoginRequest{Ticket: token}); res.Code != uint32(frameworkv1.Code_CODE_OK) {
		t.Fatal(res)
	}
	id := uint64(1)
	query := func(want int64) string {
		t.Helper()
		id++
		res := exchange(t, conn, id, uint32(gamev1.CommandShopGet), &gamev1.ShopGetRequest{OfferId: 1001})
		var body gamev1.ShopGetResponse
		if res.Code != uint32(frameworkv1.Code_CODE_OK) || proto.Unmarshal(res.Body, &body) != nil || body.Price != want || body.ItemName != "生命药水" || body.ConfigVersion == "" {
			t.Fatalf("shop: %v / %v", res, &body)
		}
		return body.ConfigVersion
	}
	old := query(10)
	write([]byte("broken"))
	if err := a.ReloadGameData(); err == nil {
		t.Fatal("invalid package accepted")
	}
	if query(10) != old {
		t.Fatal("failed reload changed version")
	}
	raw, err := os.ReadFile("../../configs/schema/game.json")
	if err != nil {
		t.Fatal(err)
	}
	schema, err := gamedata.DecodeSchema(raw)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := gamedata.Parse(schema, generated.Default())
	if err != nil {
		t.Fatal(err)
	}
	pkg.Tables["Offers"][0]["Price"] = json.RawMessage(`25`)
	data, err := gamedata.Build(schema, pkg.Tables)
	if err != nil {
		t.Fatal(err)
	}
	write(data)
	if err := a.ReloadGameData(); err != nil {
		t.Fatal(err)
	}
	if query(25) == old {
		t.Fatal("version unchanged")
	}
	pkg.Tables["Offers"] = []gamedata.Row{}
	data, err = gamedata.Build(schema, pkg.Tables)
	if err != nil {
		t.Fatal(err)
	}
	write(data)
	if err := a.ReloadGameData(); err != nil {
		t.Fatal(err)
	}
	id++
	res := exchange(t, conn, id, uint32(gamev1.CommandShopGet), &gamev1.ShopGetRequest{OfferId: 1001})
	if res.Code != uint32(gamev1.Code_CODE_NOT_FOUND) {
		t.Fatal("deleted offer survived", res)
	}
}
func TestRejectInvalidInitialConfiguration(t *testing.T) {
	cfg := settings(t)
	cfg.GameDataFile = filepath.Join(t.TempDir(), "missing.json")
	if _, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("missing explicit package silently replaced by embedded sample")
	}
}
