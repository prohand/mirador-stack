// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/bougou/go-ipmi/pkg/types"

	"mirador-stack/internal/agent/config"
)

// Revue du 16/12, SPEC § 230 : la session IPMI est demandée au niveau
// « User » (lecture), jamais « Administrator » (défaut de la bibliothèque).
func TestIPMINiveauUser(t *testing.T) {
	c, err := clientIPMI(netip.MustParseAddrPort("192.0.2.20:623"), config.Bmc{Utilisateur: "lecture", MotDePasse: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if n := c.SessionPrivilegeLevel(); n != types.PrivilegeLevelUser {
		t.Errorf("niveau de session %v, attendu User", n)
	}
}

// fausseSession : Connect échoue ; Close compté.
type fausseSession struct{ fermee int }

func (f *fausseSession) Connect(context.Context) error {
	return errors.New("SetSessionPrivilegeLevel failed")
}
func (f *fausseSession) Close(context.Context) error { f.fermee++; return nil }

// Revue du 16/12, SPEC § 230 : un échec de Connect ferme quand même la
// connexion (socket UDP, session déjà active sur la carte).
func TestIPMIFermeeSiConnexionEchoue(t *testing.T) {
	f := &fausseSession{}
	if err := connecterIPMI(context.Background(), f); err == nil {
		t.Fatal("échec de connexion non rendu")
	}
	if f.fermee != 1 {
		t.Errorf("Close appelé %d fois après un échec, attendu 1", f.fermee)
	}
}
