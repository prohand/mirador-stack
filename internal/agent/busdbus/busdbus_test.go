// SPDX-License-Identifier: GPL-3.0-or-later

package busdbus

import (
	"net"
	"path/filepath"
	"testing"
	"time"
)

// Un bus qui accepte la connexion sans jamais répondre ne bloque pas l'agent.
func TestBusMuet(t *testing.T) {
	prise := filepath.Join(t.TempDir(), "bus")
	l, err := net.Listen("unix", prise)
	if err != nil {
		t.Skip("pas de prise unix ici : ", err)
	}
	defer l.Close()
	go func() {
		for {
			if _, err := l.Accept(); err != nil {
				return
			}
		}
	}()
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path="+prise)
	fini := make(chan error, 1)
	go func() { _, err := connecter(100 * time.Millisecond); fini <- err }()
	select {
	case err := <-fini:
		if err == nil {
			t.Error("connecté à un bus muet")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("toujours bloqué après 10 s")
	}
}
