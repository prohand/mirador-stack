// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// bancVagues : machines en ligne qui prennent la version qu'on leur donne,
// comme un vrai agent (programme amd64 seulement).
type bancVagues struct {
	*banc
	t   *testing.T
	t0  time.Time
	min int
}

func nouveauBancVagues(t *testing.T) *bancVagues {
	b := &bancVagues{banc: nouveauBanc(t), t: t, t0: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)}
	for _, v := range []string{"0.6.0", "0.7.0", "0.7.1"} {
		b.sql(`INSERT INTO versions_binaires(produit, version, architecture, sha256, taille, signature, publiee_le) VALUES ('mirador-agent', ?, 'amd64', 'x', 1, 'x', 1)`, v)
	}
	return b
}

func (b *bancVagues) sql(q string, args ...any) {
	b.t.Helper()
	if _, err := b.db.Exec(q, args...); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bancVagues) machine(id int, nom, groupe, arch, cible string) {
	b.t.Helper()
	b.sql(`INSERT INTO machines(id, nom, statut, groupe, architecture, version_agent, version_cible, cree_le, vu_le, battement_le) VALUES (?, ?, 'approuvee', ?, ?, '0.6.0', ?, 0, 0, ?)`,
		id, nom, groupe, arch, cible, b.t0.Unix())
}

func (b *bancVagues) lancer(version string, vagues ...Vague) {
	b.t.Helper()
	if err := LancerDeploiement(ctx, b.db, version, vagues, "admin", b.maintenant()); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bancVagues) maintenant() time.Time { return b.t0.Add(time.Duration(b.min) * time.Minute) }

func (b *bancVagues) passer(minutes int) *Deploiement {
	b.t.Helper()
	for range minutes {
		b.min++
		parc, _ := CibleGlobale(ctx, b.db)
		b.sql(`UPDATE machines SET battement_le = ?`, b.maintenant().Unix())
		b.sql(`UPDATE machines SET version_agent = CASE WHEN version_cible != '' THEN version_cible WHEN ?1 != '' THEN ?1 ELSE version_agent END WHERE architecture = 'amd64' AND nom != 'pc-windows'`, parc)
		if _, err := AvancerDeploiement(ctx, b.db, b.maintenant()); err != nil {
			b.t.Fatal(err)
		}
	}
	d, err := LireDeploiement(ctx, b.db)
	if err != nil {
		b.t.Fatal(err)
	}
	return d
}

func (b *bancVagues) cible(nom string) (propre, version string) {
	b.t.Helper()
	if err := b.db.QueryRow(`SELECT version_cible, version_agent FROM machines WHERE nom = ?`, nom).Scan(&propre, &version); err != nil {
		b.t.Fatal(err)
	}
	return propre, version
}

// Une machine qui ne peut pas prendre la version bloquait le déploiement sans
// fin, sans pause ni message.
func TestVaguesLaissentLesMachinesHorsCompte(t *testing.T) {
	b := nouveauBancVagues(t)
	b.machine(1, "essai", "test", "amd64", "")
	b.machine(2, "figee", "test", "amd64", "0.6.0") // version fixée par l'administrateur
	b.machine(3, "raspberry", "test", "arm", "")    // pas de programme publié
	b.machine(4, "pc-windows", "test", "amd64", "") // pas de mise à jour automatique
	b.sql(`UPDATE machines SET capacites = 'sauvegardes' WHERE id = 4`)
	b.machine(5, "prod", "prod", "amd64", "")
	b.lancer("0.7.0", Vague{Genre: "groupe", Valeur: "test"})

	if propre, _ := b.cible("figee"); propre != "0.6.0" {
		t.Errorf("version fixée par l'administrateur remplacée : %q", propre)
	}
	d := b.passer(2)
	ms, _ := ListerMachines(ctx, b.db)
	e := EtatsVagues(d, ms, b.maintenant())[0]
	if e.Total != 1 || e.AJour != 1 || !slices.Equal(e.Fixees, []string{"figee"}) || !slices.Equal(e.SansProgramme, []string{"pc-windows", "raspberry"}) {
		t.Errorf("vague : %+v", e)
	}
	if d = b.passer(100); !d.Fini {
		t.Fatalf("pas terminé : pause %v %q", d.Pause, d.Raison)
	}
	if propre, v := b.cible("figee"); propre != "0.6.0" || v != "0.6.0" {
		t.Errorf("figée à la fin : %q, %q", propre, v)
	}
	if _, v := b.cible("prod"); v != "0.7.0" {
		t.Errorf("prod : %q", v)
	}
}

// Une machine ajoutée au groupe après le lancement reçoit aussi la version ;
// un programme publié en route la fait entrer dans le compte.
func TestVagueServieAuxMachinesArrivees(t *testing.T) {
	b := nouveauBancVagues(t)
	b.machine(1, "essai", "test", "amd64", "")
	b.machine(2, "prod", "prod", "amd64", "")
	b.machine(3, "raspberry", "test", "arm", "")
	b.lancer("0.7.0", Vague{Genre: "groupe", Valeur: "test"})
	b.passer(10)
	b.machine(4, "nouvelle", "test", "amd64", "")
	b.passer(2)
	if propre, v := b.cible("nouvelle"); propre != "0.7.0" || v != "0.7.0" {
		t.Errorf("arrivée en cours : cible %q, version %q", propre, v)
	}
	if propre, _ := b.cible("prod"); propre != "" {
		t.Errorf("machine d'une vague pas lancée déjà servie : %q", propre)
	}
	b.sql(`INSERT INTO versions_binaires(produit, version, architecture, sha256, taille, signature, publiee_le) VALUES ('mirador-agent', '0.7.0', 'arm', 'x', 1, 'x', 1)`)
	b.passer(1)
	if propre, _ := b.cible("raspberry"); propre != "0.7.0" {
		t.Errorf("programme publié en route : cible %q", propre)
	}
	b.sql(`UPDATE machines SET version_agent = '0.7.0' WHERE nom = 'raspberry'`)
	if d := b.passer(100); !d.Fini {
		t.Fatalf("pas terminé : pause %v %q", d.Pause, d.Raison)
	}
}

// Déploiement arrêté (version ratée), puis le suivant : les versions laissées
// par les vagues ne sont pas prises pour un choix de l'administrateur.
func TestVaguesApresUnDeploiementArrete(t *testing.T) {
	b := nouveauBancVagues(t)
	b.machine(1, "essai", "test", "amd64", "")
	b.machine(2, "voisine", "test", "amd64", "")
	b.machine(3, "figee", "test", "amd64", "0.6.0")
	b.machine(4, "prod", "prod", "amd64", "")
	b.lancer("0.7.0", Vague{Genre: "groupe", Valeur: "test"})
	b.passer(5)
	if err := ArreterDeploiement(ctx, b.db, "admin", b.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.lancer("0.7.1", Vague{Genre: "machine", Valeur: "prod"}, Vague{Genre: "groupe", Valeur: "test"})
	if d := b.passer(150); !d.Fini {
		t.Fatalf("pas terminé : pause %v %q", d.Pause, d.Raison)
	}
	for nom, veut := range map[string][2]string{"essai": {"", "0.7.1"}, "voisine": {"", "0.7.1"}, "prod": {"", "0.7.1"}, "figee": {"0.6.0", "0.6.0"}} {
		if propre, v := b.cible(nom); propre != veut[0] || v != veut[1] {
			t.Errorf("%s : cible propre %q, version %q (attendu %q)", nom, propre, v, veut)
		}
	}
}

// Vague où rien n'est à faire : la version n'est pas éprouvée, pause avec la
// vraie raison ; « Reprendre » continue.
func TestVagueSansMachineAServir(t *testing.T) {
	b := nouveauBancVagues(t)
	b.machine(1, "figee", "test", "amd64", "0.6.0")
	b.machine(2, "prod", "prod", "amd64", "")
	b.lancer("0.7.0", Vague{Genre: "groupe", Valeur: "test"})
	if d := b.passer(1); !d.Pause || !strings.Contains(d.Raison, "fixée à la main") {
		t.Fatalf("pause %v, raison %q", d.Pause, d.Raison)
	}
	if err := PauseDeploiement(ctx, b.db, false, "admin", b.maintenant()); err != nil {
		t.Fatal(err)
	}
	if d := b.passer(100); !d.Fini {
		t.Fatalf("« Reprendre » : pause %v %q", d.Pause, d.Raison)
	}
}

// Un arrêt ou une pause demandés pendant le passage de la minute ne sont pas
// effacés par lui.
func TestArretPendantLePassageDesVagues(t *testing.T) {
	b := nouveauBancVagues(t)
	b.machine(1, "essai", "test", "amd64", "")
	b.sql(`UPDATE machines SET version_agent = '0.7.0'`)
	for i := range 150 {
		b.lancer("0.7.0", Vague{Genre: "machine", Valeur: "essai"})
		fini := make(chan error, 1)
		go func() {
			_, err := AvancerDeploiement(ctx, b.db, b.t0) // écrit « saine »
			fini <- err
		}()
		time.Sleep(time.Duration(i) * 10 * time.Microsecond)
		if err := ArreterDeploiement(ctx, b.db, "admin", b.t0); err != nil {
			t.Fatal(err)
		}
		if err := <-fini; err != nil {
			t.Fatal(err)
		}
		if d, _ := LireDeploiement(ctx, b.db); d != nil {
			t.Fatalf("essai %d : déploiement arrêté, puis revenu", i)
		}
	}
}
