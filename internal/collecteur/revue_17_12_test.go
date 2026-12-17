// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	essais "mirador-stack/internal/sondes"
)

// Revue du 17/12 : changer seulement le nom demandé (Question) d'une sonde
// DNS avec adresse attendue compte comme un changement de motif (un par
// heure au plus) : sinon le serveur lisait une zone DNS du LAN sans délai.
func TestQuestionDNSCompte(t *testing.T) {
	g := GardeContenu{Fichier: filepath.Join(t.TempDir(), "sondes-contenu.json")}
	h := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	dns := essais.Sonde{Nom: "dns", Type: essais.DNS, Cible: "192.168.1.1", Question: "nas.lan", Contenu: "192.168.1.9"}
	if eff, _ := g.appliquer([]essais.Sonde{dns}, h); len(eff) != 1 || eff[0].Question != "nas.lan" {
		t.Fatalf("première configuration : %+v", eff)
	}
	// Changement accepté (une heure plus tard), puis un second 10 min après :
	// l'ancienne question reste posée.
	dns2 := dns
	dns2.Question = "routeur.lan"
	if eff, _ := g.appliquer([]essais.Sonde{dns2}, h.Add(61*time.Minute)); len(eff) != 1 || eff[0].Question != "routeur.lan" {
		t.Fatalf("changement après une heure : %+v", eff)
	}
	dns3 := dns
	dns3.Question = "imprimante.lan"
	eff, revoir := g.appliquer([]essais.Sonde{dns3}, h.Add(71*time.Minute))
	if len(eff) != 1 || eff[0].Question != "routeur.lan" || eff[0].Contenu != "192.168.1.9" || revoir.IsZero() {
		t.Fatalf("question changée trop tôt acceptée : %+v (revoir %v)", eff, revoir)
	}
	// Une sonde DNS sans adresse attendue n'est pas gardée (pas d'oracle).
	libre := essais.Sonde{Nom: "dns-libre", Type: essais.DNS, Cible: "192.168.1.1", Question: "a.lan"}
	if avecMotif(libre) {
		t.Error("sonde DNS sans adresse attendue gardée")
	}
}

// Fichier d'état écrit avant la revue du 17/12 (motifs sans question) :
// relu sans compter de changement pour une sonde DNS inchangée.
func TestQuestionDNSAncienEtat(t *testing.T) {
	fichier := filepath.Join(t.TempDir(), "sondes-contenu.json")
	ancien := `{"le":1765965600,"valeurs":{"dns|dns|192.168.1.1":{"contenu":"192.168.1.9"}}}`
	if err := os.WriteFile(fichier, []byte(ancien), 0o600); err != nil {
		t.Fatal(err)
	}
	g := GardeContenu{Fichier: fichier}
	dns := essais.Sonde{Nom: "dns", Type: essais.DNS, Cible: "192.168.1.1", Question: "nas.lan", Contenu: "192.168.1.9"}
	le := time.Unix(1765965600, 0)
	eff, revoir := g.appliquer([]essais.Sonde{dns}, le.Add(5*time.Minute))
	if len(eff) != 1 || eff[0].Question != "nas.lan" || !revoir.IsZero() {
		t.Fatalf("ancien état : %+v (revoir %v)", eff, revoir)
	}
	// La question est maintenant enregistrée : la changer compte.
	if e := lireEtatContenu(fichier); e.Le != 1765965600 || e.Valeurs["dns|dns|192.168.1.1"].Question != "nas.lan" {
		t.Fatalf("état réécrit : %+v", e)
	}
	dns2 := dns
	dns2.Question = "routeur.lan"
	if eff, _ := g.appliquer([]essais.Sonde{dns2}, le.Add(10*time.Minute)); len(eff) != 1 || eff[0].Question != "nas.lan" {
		t.Fatalf("question changée trop tôt acceptée : %+v", eff)
	}
	// Ancien état et contenu changé en même temps : l'ancien motif ne peut
	// pas être remis en entier, la sonde attend.
	if err := os.WriteFile(fichier, []byte(ancien), 0o600); err != nil {
		t.Fatal(err)
	}
	dns3 := dns2
	dns3.Contenu = "192.168.1.10"
	if eff, _ := g.appliquer([]essais.Sonde{dns3}, le.Add(10*time.Minute)); len(eff) != 0 {
		t.Fatalf("sonde changée sans ancienne question : %+v", eff)
	}
}
