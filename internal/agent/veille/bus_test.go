// SPDX-License-Identifier: GPL-3.0-or-later

package veille

import (
	"bufio"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"mirador-stack/internal/protocole"
)

// busPrive lance un dbus-daemon de test (sauté s'il n'est pas installé) et
// le donne comme bus système à l'agent.
func busPrive(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon absent")
	}
	adresse := "unix:path=" + filepath.Join(t.TempDir(), "bus")
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--nopidfile", "--print-address", "--address="+adresse)
	sortie, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ligne, err := bufio.NewReader(sortie).ReadString('\n')
	if err != nil {
		t.Skip("dbus-daemon : ", err)
	}
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", strings.TrimSpace(ligne))
	return strings.TrimSpace(ligne)
}

// fauxSystemd : prend le nom org.freedesktop.systemd1 et répond à Subscribe.
func fauxSystemd(t *testing.T, adresse string, abonne chan<- struct{}) *dbus.Conn {
	t.Helper()
	c, err := dbus.Connect(adresse)
	if err != nil {
		t.Fatal(err)
	}
	methodes := map[string]any{
		"Subscribe": func() *dbus.Error { abonne <- struct{}{}; return nil },
		"ListUnitsFiltered": func([]string) ([]uniteEchouee, *dbus.Error) {
			return nil, nil
		},
	}
	if err := c.ExportMethodTable(methodes, "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager"); err != nil {
		t.Fatal(err)
	}
	if r, err := c.RequestName(nomSystemd, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("nom systemd : %v %v", r, err)
	}
	return c
}

func emettreEchec(t *testing.T, c *dbus.Conn, unite string) {
	t.Helper()
	if err := c.Emit(dbus.ObjectPath("/org/freedesktop/systemd1/unit/"+unite), ifaceProps+".PropertiesChanged",
		"org.freedesktop.systemd1.Unit", map[string]dbus.Variant{"ActiveState": dbus.MakeVariant("failed")}, []string{}); err != nil {
		t.Fatal(err)
	}
}

// Sur un vrai bus : le faux signal d'un autre programme est ignoré, celui
// de systemd est vu, y compris après une relance de systemd (nouveau nom).
func TestVeilleBusReel(t *testing.T) {
	adresse := busPrive(t)
	abonne := make(chan struct{}, 4)
	systemd := fauxSystemd(t, adresse, abonne)

	var mu sync.Mutex
	var recus []string
	v := &Veilleur{Systemd: true, Signaler: func(e protocole.EvenementAgent) {
		mu.Lock()
		recus = append(recus, e.Objet)
		mu.Unlock()
	}}
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	v.Proc = t.TempDir() // pas de vmstat : seule la veille systemd tourne
	go v.Tourner(ctx)
	attendre := func(quoi string) {
		t.Helper()
		select {
		case <-abonne:
		case <-time.After(5 * time.Second):
			t.Fatal(quoi)
		}
	}
	attendre("pas d'abonnement à systemd")

	pirate, err := dbus.Connect(adresse)
	if err != nil {
		t.Fatal(err)
	}
	defer pirate.Close()
	emettreEchec(t, pirate, "nginx_2eservice")
	emettreEchec(t, systemd, "vrai_2eservice")

	vus := func(n int) []string {
		t.Helper()
		limite := time.Now().Add(5 * time.Second)
		for time.Now().Before(limite) {
			mu.Lock()
			l := append([]string(nil), recus...)
			mu.Unlock()
			if len(l) >= n {
				time.Sleep(100 * time.Millisecond) // un faux signal en retard se verrait
				mu.Lock()
				l = append([]string(nil), recus...)
				mu.Unlock()
				return l
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), recus...)
	}
	if l := vus(1); len(l) != 1 || l[0] != "vrai.service" {
		t.Fatalf("signalés : %q", l)
	}

	// Relance de systemd : nouveau nom unique, nouvel abonnement.
	_ = systemd.Close()
	systemd = fauxSystemd(t, adresse, abonne)
	defer systemd.Close()
	attendre("pas de nouvel abonnement après la relance de systemd")
	emettreEchec(t, pirate, "pirate_2eservice")
	emettreEchec(t, systemd, "apres_2eservice")
	if l := vus(2); len(l) != 2 || l[1] != "apres.service" {
		t.Fatalf("après relance : %q", l)
	}
}
