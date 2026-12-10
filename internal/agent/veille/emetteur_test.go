// SPDX-License-Identifier: GPL-3.0-or-later

package veille

import (
	"testing"

	"github.com/godbus/dbus/v5"

	"mirador-stack/internal/protocole"
)

// SPEC § 181 (revue du 10/12) : un signal PropertiesChanged émis par un
// autre programme que systemd (« gdbus emit --system … ») est ignoré ; le
// nom unique de systemd suit ses relances, annoncées par le bus seul.
func TestSignalHorsSystemdIgnore(t *testing.T) {
	var recus []protocole.EvenementAgent
	v := &Veilleur{Signaler: func(e protocole.EvenementAgent) { recus = append(recus, e) }}
	sig := func(emetteur string) *dbus.Signal {
		return &dbus.Signal{Sender: emetteur, Path: "/org/freedesktop/systemd1/unit/nginx_2eservice",
			Name: "org.freedesktop.DBus.Properties.PropertiesChanged",
			Body: []any{"org.freedesktop.systemd1.Unit", map[string]dbus.Variant{"ActiveState": dbus.MakeVariant("failed")}, []string{}}}
	}
	// Nom de systemd encore inconnu : rien n'est cru.
	v.traiter(sig(":1.1"))
	if len(recus) != 0 {
		t.Fatalf("signal cru sans systemd connu : %+v", recus)
	}
	v.noterSystemd(":1.1")
	v.traiter(sig(":1.42"))                    // utilisateur local
	v.traiter(sig("org.freedesktop.systemd1")) // nom connu écrit à la main : jamais l'émetteur réel
	v.traiter(sig(""))
	if len(recus) != 0 {
		t.Fatalf("faux signal cru : %+v", recus)
	}
	v.traiter(sig(":1.1"))
	if len(recus) != 1 || recus[0].Objet != "nginx.service" {
		t.Fatalf("vrai signal de systemd : %+v", recus)
	}

	// Relance de systemd : nouveau nom annoncé par le bus.
	changement := func(emetteur, nom, nouveau string) *dbus.Signal {
		return &dbus.Signal{Sender: emetteur, Path: "/org/freedesktop/DBus", Name: "org.freedesktop.DBus.NameOwnerChanged",
			Body: []any{nom, ":1.1", nouveau}}
	}
	if _, ok := changementSystemd(changement(":1.42", nomSystemd, ":1.42")); ok {
		t.Error("NameOwnerChanged émis par un utilisateur : cru")
	}
	if _, ok := changementSystemd(changement(nomBus, "org.exemple.Autre", ":1.9")); ok {
		t.Error("changement d'un autre nom : cru")
	}
	nouveau, ok := changementSystemd(changement(nomBus, nomSystemd, ":1.7"))
	if !ok || nouveau != ":1.7" {
		t.Fatalf("relance de systemd non vue : %q %v", nouveau, ok)
	}
	v.noterSystemd(nouveau)
	recus = nil
	v.traiter(sig(":1.1")) // ancien nom : plus cru
	if len(recus) != 0 {
		t.Errorf("ancien nom de systemd encore cru : %+v", recus)
	}
	if nouveau, ok := changementSystemd(changement(nomBus, nomSystemd, "")); !ok || nouveau != "" {
		t.Errorf("départ de systemd : %q %v", nouveau, ok)
	}
}
