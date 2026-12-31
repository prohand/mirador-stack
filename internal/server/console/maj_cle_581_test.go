// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/majserveur"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/signature"
)

// Raison donnée pour chaque machine sans la nouvelle clé (SPEC § 581).
func TestSuiviCle(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	const e, autre = "0123456789abcdef", "fedcba9876543210"
	m := func(nom, cle string, f func(*flotte.InfoMachine)) flotte.InfoMachine {
		x := flotte.InfoMachine{Nom: nom, Statut: "approuvee", Version: "0.59.0", CleDouble: cle, BattementLe: now.Unix()}
		if f != nil {
			f(&x)
		}
		return x
	}
	vieux := func(x *flotte.InfoMachine) { x.BattementLe = now.Add(-25 * time.Hour).Unix() }
	s := construireSuiviCle([]flotte.InfoMachine{
		m("passee", e, nil), m("deux-cles", autre+","+e, nil), m("passee-muette", e, vieux),
		m("echec", "aucune", func(x *flotte.InfoMachine) { x.MajEchec = "0.60.0 : refusée" }),
		m("autre", autre, nil), m("muette", "aucune", vieux), m("coupee", "manuelle", nil), m("ancien", "", nil), m("attente", "aucune", nil),
		m("windows", "manuelle", func(x *flotte.InfoMachine) { x.Capacites = protocole.CapaciteSauvegardes }),
		m("switch", "", func(x *flotte.InfoMachine) { x.Version = "" }),
		m("demande", "", func(x *flotte.InfoMachine) { x.Statut = "attente" }),
	}, e, now)
	if s.Total != 9 || s.Passees != 3 || s.NonConcernees != 1 || s.Complet() {
		t.Errorf("%+v", s)
	}
	voulu := []string{"echec", "autre", "muette", "coupee", "ancien", "attente"}
	if len(s.Groupes) != len(voulu) {
		t.Fatalf("%+v", s.Groupes)
	}
	for i, g := range s.Groupes {
		if len(g.Machines) != 1 || g.Machines[0] != voulu[i] || g.Titre == "" || g.Aide == "" {
			t.Errorf("groupe %d : %+v, voulu %s", i, g, voulu[i])
		}
	}
	if s := construireSuiviCle([]flotte.InfoMachine{m("a", e, nil)}, e, now); !s.Complet() || len(s.Groupes) != 0 {
		t.Errorf("tout passé : %+v", s)
	}
	if s := construireSuiviCle(nil, e, now); s.Complet() {
		t.Error("aucune machine : pas « toutes »")
	}
}

func TestPageSuiviCle(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "nas", "pve1")
	b.executer(t, "UPDATE machines SET version_agent = '0.59.0', cle_double = 'aucune', battement_le = ?", b.h.maintenant().Unix())
	b.c.opt.MajEtat = t.TempDir()
	_, corps, _ := b.get(cl, "/updates")
	pageContient(t, corps, nil, []string{"cle-machines", "nouvelle clé : "}) // pas de nouvelle clé : rien à suivre
	pub, priv, _ := ed25519.GenerateKey(nil)
	k, _ := signature.NouvellePrivee()
	cle, _ := k.Publique()
	e := majagent.EmpreinteCle(cle)
	a, _ := signature.SignerAnnonce(priv, cle)
	doc, _ := json.Marshal(a)
	if err := flotte.DefinirClesPubliques(t.Context(), b.db, base64.StdEncoding.EncodeToString(pub), "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if err := flotte.DefinirNouvelleCle(t.Context(), b.db, string(doc), "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	service := func(cles ...string) {
		if err := majserveur.EcrireJSON(b.c.opt.MajEtat, majserveur.NomService, majserveur.InfoService{Cles: cles}, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b.executer(t, "UPDATE machines SET cle_double = ? WHERE nom = 'nas'", e)
	service("3f9a1c0be47d2e58")
	_, corps, _ = b.get(cl, "/updates")
	pageContient(t, corps, []string{"nouvelle clé : 1 / 2 machines", "<strong>En attente</strong>", `href="/machines/pve1"`, "installer-maj-serveur.sh"}, []string{"Toutes les machines ont"})
	// Toutes passées, mais pas le service du serveur : pas encore fini.
	b.executer(t, "UPDATE machines SET cle_double = ?", e)
	_, corps, _ = b.get(cl, "/updates")
	pageContient(t, corps, []string{"2 / 2 machines", "installer-maj-serveur.sh"}, []string{"Toutes les machines ont"})
	service("3f9a1c0be47d2e58", e)
	_, corps, _ = b.get(cl, "/updates")
	pageContient(t, corps, []string{"Toutes les machines ont la nouvelle clé."}, []string{"installer-maj-serveur.sh"})
}
