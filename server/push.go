package server

import (
	"errors"
	fw "game.local/server/gen/framework/v1"
	"game.local/server/notification"
	"game.local/server/session"
	"game.local/server/transport"
	"game.local/server/wire"
)

// SendPush 是玩家层使用的连接投递适配；不负责归属校验，业务应使用通知服务。
func (s *Server) SendPush(id uint64, msg *fw.Envelope) error {
	err := s.tcp.Send(id, msg)
	switch {
	case errors.Is(err, session.ErrClosed):
		return notification.ErrOffline
	case errors.Is(err, transport.ErrBackpressure):
		return notification.ErrBackpressure
	case errors.Is(err, transport.ErrDraining):
		return notification.ErrDraining
	case errors.Is(err, wire.ErrFrameSize):
		return notification.ErrInvalidMessage
	}
	return err
}
