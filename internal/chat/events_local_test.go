package chat

import "testing"

func TestToLocalReachesOnlyLocalClients(t *testing.T) {
	b := NewBus()
	local, leaveLocal := b.Connect()
	defer leaveLocal()
	phone, leavePhone := b.Connect()
	defer leavePhone()
	local.SetLocal()
	b.ToLocal(Event{"type": "open_session", "provider": "claude", "sessionId": "s1"})
	select {
	case data := <-local.Out:
		if string(data) != `{"provider":"claude","sessionId":"s1","type":"open_session"}` {
			t.Fatalf("event %s", data)
		}
	default:
		t.Fatal("the local client got nothing")
	}
	select {
	case data := <-phone.Out:
		t.Fatalf("a client elsewhere got %s", data)
	default:
	}
}
