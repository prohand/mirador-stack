// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Jeton de déploiement (SPEC § 170) : un jeton pour N machines, chacune en
// attente d'approbation, suivie par sa propre ligne.
func TestJetonDeploiement(t *testing.T) {
	b := nouveauBanc(t)
	// Contrôles à la création.
	for _, cas := range []struct {
		duree    time.Duration
		machines int
		e        Etiquettes
	}{
		{time.Hour, 1, Etiquettes{}},
		{time.Hour, DeploiementMax + 1, Etiquettes{}},
		{31 * 24 * time.Hour, 10, Etiquettes{}},
		{time.Hour, 10, Etiquettes{Nom: "pc1"}},
		{time.Hour, 10, Etiquettes{TypeMachine: "collecteur"}},
	} {
		if _, err := CreerJetonDeploiement(ctx, b.db, cas.duree, cas.machines, cas.e, "admin", t0); err == nil {
			t.Errorf("accepté à tort : %+v", cas)
		}
	}
	jeton, err := CreerJetonDeploiement(ctx, b.db, 30*24*time.Hour, 2, Etiquettes{Site: "siege", Groupe: "postes"}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}

	// Binaire d'installation : servi tant qu'il reste des places.
	embarque := filepath.Join(b.dir, "agent")
	b.f.opt.DossierAgent = embarque
	_ = os.MkdirAll(embarque, 0o750)
	_ = os.WriteFile(filepath.Join(embarque, "mirador-agent-windows-amd64.exe"), []byte("exe"), 0o600)
	url := protocole.CheminInstallationBinaire + "?arch=amd64&systeme=windows"
	if w := b.requete(http.MethodGet, url, jeton, nil, ""); w.Code != http.StatusOK {
		t.Fatalf("binaire avec jeton de déploiement : %d", w.Code)
	}

	// Deux machines : chacune en attente, avec les étiquettes du jeton.
	if rep := b.enroler(t, jeton, idA, "pc-a", "198.51.100.1"); rep.Statut != protocole.EnAttente || rep.Nom != "pc-a" {
		t.Fatalf("pc-a : %+v", rep)
	}
	// Nom déjà pris : refusé sans consommer de place.
	const idC = "00000000000000000000000000000001"
	if rep := b.enroler(t, jeton, idC, "pc-a", "198.51.100.3"); rep.Statut != protocole.Refuse {
		t.Fatalf("nom pris accepté : %+v", rep)
	}
	if rep := b.enroler(t, jeton, idB, "pc-b", "198.51.100.2"); rep.Statut != protocole.EnAttente {
		t.Fatalf("pc-b : %+v", rep)
	}
	var site, groupe string
	if err := b.db.QueryRow(`SELECT site, groupe FROM machines WHERE nom = 'pc-b'`).Scan(&site, &groupe); err != nil || site != "siege" || groupe != "postes" {
		t.Fatalf("étiquettes : %q %q %v", site, groupe, err)
	}
	// Épuisé : une 3e machine est refusée, le binaire n'est plus servi.
	if rep := b.enroler(t, jeton, idC, "pc-c", "198.51.100.3"); rep.Statut != protocole.Refuse {
		t.Fatalf("3e machine acceptée : %+v", rep)
	}
	if w := b.requete(http.MethodGet, url, jeton, nil, "198.51.100.9"); w.Code != http.StatusUnauthorized {
		t.Fatalf("binaire servi avec un jeton épuisé : %d", w.Code)
	}
	// Une autre installation ne peut pas suivre la demande de pc-a.
	if rep := b.enroler(t, jeton, idC, "pc-a", "198.51.100.3"); rep.Statut != protocole.Refuse {
		t.Fatalf("pc-a suivi par une autre installation : %+v", rep)
	}

	// Jeton expiré : les machines en attente restent suivies et reçoivent
	// leur token une fois approuvées.
	if _, err := b.db.Exec(`UPDATE jetons_enrolement SET expire_le = ?`, t0.Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := Approuver(ctx, b.db, "pc-a", true, "admin", t0); err != nil {
		t.Fatal(err)
	}
	rep := b.enroler(t, jeton, idA, "pc-a", "198.51.100.1")
	if rep.Statut != protocole.Approuve || rep.Token == "" {
		t.Fatalf("pc-a approuvée : %+v", rep)
	}
	// Token remis : la ligne de pc-a ne sert plus.
	if rep := b.enroler(t, jeton, idA, "pc-a", "198.51.100.1"); rep.Statut != protocole.Refuse {
		t.Fatalf("2e token remis : %+v", rep)
	}
	if rep := b.enroler(t, jeton, idB, "pc-b", "198.51.100.2"); rep.Statut != protocole.EnAttente {
		t.Fatalf("pc-b toujours en attente : %+v", rep)
	}
}
