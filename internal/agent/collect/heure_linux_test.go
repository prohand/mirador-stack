// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

// Vrai bus D-Bus, avec un faux timedated : la demande est celle que systemd
// comprend.
func TestHeureDBus(t *testing.T) {
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon absent")
	}
	cmd := exec.Command(bin, "--session", "--nofork", "--print-address", "--address=unix:dir="+t.TempDir())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	adr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skip("bus d'essai pas lancé")
	}
	adr = strings.TrimSpace(adr)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", adr)
	if _, _, _, err := lireHeureDBus(context.Background()); err == nil {
		t.Fatal("sans timedated : erreur attendue")
	}
	srv, err := dbus.Connect(adr)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	p, err := prop.Export(srv, "/org/freedesktop/timedate1", prop.Map{"org.freedesktop.timedate1": {
		"NTPSynchronized": {Value: true, Emit: prop.EmitFalse}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.RequestName("org.freedesktop.timedate1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	for _, v := range []bool{true, false} {
		p.SetMust("org.freedesktop.timedate1", "NTPSynchronized", v)
		if ok, timesyncd, _, err := lireHeureDBus(context.Background()); err != nil || ok != v || timesyncd {
			t.Errorf("%v %v, attendu %v (timesyncd %v)", ok, err, v, timesyncd)
		}
	}
	// systemd-timesyncd présent : son serveur.
	if _, err := prop.Export(srv, "/org/freedesktop/timesync1", prop.Map{"org.freedesktop.timesync1.Manager": {
		"ServerName": {Value: "ntp.example.org", Emit: prop.EmitFalse}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.RequestName("org.freedesktop.timesync1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if r, err := lireHeureLinux(); err != nil || r != (releveHeure{EtatConnu: true, Service: "systemd-timesyncd", Serveur: "ntp.example.org"}) {
		t.Errorf("timesyncd : %+v %v", r, err)
	}
}
