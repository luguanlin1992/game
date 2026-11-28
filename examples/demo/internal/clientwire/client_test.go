package clientwire

import (
	gamev1 "example.local/demo/gen/client/v1"
	fw "game.local/server/gen/framework/v1"
	"game.local/server/wire"
	"google.golang.org/protobuf/proto"
	"net"
	"testing"
	"time"
)

func TestPushBetweenResponses(t *testing.T) {
	c, s := net.Pipe()
	defer s.Close()
	pushes := make(chan string, 1)
	client := New(c, func(msg *fw.Envelope) error { pushes <- string(msg.Body); return nil })
	defer client.Close()
	go func() {
		for i := 0; i < 2; i++ {
			req, err := wire.Read(s, 256<<10)
			if err != nil {
				return
			}
			body, _ := proto.Marshal(&fw.LoginResponse{PushEnabled: true})
			wire.Write(s, &fw.Envelope{ProtocolVersion: 1, Kind: fw.Kind_KIND_RESPONSE, Command: req.Command, RequestId: req.RequestId, Body: body}, 256<<10)
			if i == 0 {
				wire.Write(s, &fw.Envelope{ProtocolVersion: 1, Kind: fw.Kind_KIND_PUSH, Command: uint32(gamev1.PushCommand_PUSH_NOTICE), Body: []byte("notice")}, 256<<10)
			}
		}
	}()
	if err := client.Exchange(1, uint32(gamev1.Command_COMMAND_LOGIN), &fw.LoginRequest{AcceptPush: true}, &fw.LoginResponse{}, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := client.Exchange(2, uint32(gamev1.CommandPing), &fw.LoginRequest{}, &fw.LoginResponse{}, time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-pushes:
		if got != "notice" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("push lost")
	}
}
