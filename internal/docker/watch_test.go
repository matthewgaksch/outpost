package docker

import "testing"

func TestWorkspaceSubscription(t *testing.T) {
	m := &Manager{}
	ch, stop := m.WatchStatus(map[string]bool{"one": true})
	m.notifyStatus("two")
	if len(ch) > 0 {
		t.Fatal("unrelated event")
	}
	m.notifyStatus("one")
	m.notifyStatus("one")
	if len(ch) != 1 {
		t.Fatal("events not coalesced")
	}
	<-ch
	stop()
	m.notifyStatus("one")
	if len(ch) != 0 {
		t.Fatal("still subscribed")
	}
}
