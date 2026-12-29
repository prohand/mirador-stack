// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sauvegarderVers : une sauvegarde avec ces destinations, puis ce qui est
// retenu de la première.
func sauvegarderVers(t *testing.T, p *Planificateur, r Reglages, nom string) RelectureDistante {
	t.Helper()
	r.Actif = false
	if err := EcrireReglages(ctx, p.Sources.DB, r, "test", p.Maintenant()); err != nil {
		t.Fatal(err)
	}
	if _, err := Demander(ctx, p.Sources.DB, "commande", false, false, p.Maintenant()); err != nil {
		t.Fatal(err)
	}
	if err := p.Tour(ctx); err != nil {
		t.Fatal(err)
	}
	l, err := LireRelecturesDistantes(ctx, p.Sources.DB)
	if err != nil {
		t.Fatal(err)
	}
	return l[nom]
}

func TestRelectureDistanteSFTP(t *testing.T) {
	src := preparer(t)
	maintenant := t0
	p := planificateurTest(t, src, &maintenant)
	pemCle, pub := cleClientSSH(t)
	adresse, empreinte := serveurSFTP(t, pub)
	distant := t.TempDir()
	r := ReglagesDefaut()
	r.SFTP = &SFTP{Hote: adresse, Utilisateur: "mirador", Dossier: distant, EmpreinteHote: empreinte, CleSSH: pemCle}
	r, err := PreparerSecrets(r, Reglages{}, cle)
	if err != nil {
		t.Fatal(err)
	}
	nom := "sftp " + adresse
	if l := r.NomsDistantes(); len(l) != 1 || l[0] != nom {
		t.Fatalf("destinations : %v", l)
	}
	bonne := sauvegarderVers(t, p, r, nom)
	if bonne.Le == 0 || bonne.Erreur != "" || bonne.Empechee != "" {
		t.Fatalf("première copie : %+v", bonne)
	}
	if l, _ := filepath.Glob(filepath.Join(src.Dossier, prefixeVerification+"*")); len(l) != 0 {
		t.Errorf("fichiers de travail restés : %v", l)
	}
	// Le mois n'est pas passé : pas un octet téléchargé.
	maintenant = maintenant.Add(20 * 24 * time.Hour)
	if x := sauvegarderVers(t, p, r, nom); x != bonne {
		t.Errorf("relue trop tôt : %+v", x)
	}
	// Un octet abîmé sur le NAS, que la taille ne montre pas.
	abimer := func(e Execution) {
		t.Helper()
		f := filepath.Join(distant, filepath.Base(e.Fichier))
		brut, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		brut[len(brut)/2] ^= 1
		if err := os.WriteFile(f, brut, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h, err := Historique(ctx, src.DB, 1)
	if err != nil {
		t.Fatal(err)
	}
	abimer(h[0])
	maintenant = maintenant.Add(11 * 24 * time.Hour)
	if err := p.relireDistantes(ctx, r); err != nil {
		t.Fatal(err)
	}
	l, _ := LireRelecturesDistantes(ctx, src.DB)
	if x := l[nom]; x.Erreur == "" || x.Archive != filepath.Base(h[0].Fichier) {
		t.Fatalf("copie abîmée pas vue : %+v", x)
	}
	// Relue seulement quand il y en a une nouvelle, sans attendre un mois.
	maintenant = maintenant.Add(time.Hour)
	if err := p.relireDistantes(ctx, r); err != nil {
		t.Fatal(err)
	}
	if l2, _ := LireRelecturesDistantes(ctx, src.DB); l2[nom] != l[nom] {
		t.Errorf("même copie relue pour rien : %+v", l2[nom])
	}
	if x := sauvegarderVers(t, p, r, nom); x.Erreur != "" || x.Le != maintenant.Unix() {
		t.Errorf("après réparation : %+v", x)
	}
	// Copie effacée, puis copie plus courte : vues sans télécharger.
	d, h2 := p.distantes(r)[0], path.Join(distant, "absente")
	if err := controlerDistante(ctx, d, "absente", 10, cle, src.Dossier); err == nil || !strings.Contains(err.Error(), "absente") {
		t.Errorf("copie absente : %v", err)
	}
	_ = os.WriteFile(h2, []byte("court"), 0o600)
	if err := controlerDistante(ctx, d, "absente", 10, cle, src.Dossier); err == nil || !strings.Contains(err.Error(), "5 octets") {
		t.Errorf("copie tronquée : %v", err)
	}
	// Destination retirée des réglages : oubliée, son alerte aussi.
	r.SFTP = nil
	sauvegarderVers(t, p, r, nom)
	if l, _ := LireRelecturesDistantes(ctx, src.DB); len(l) != 0 {
		t.Errorf("destination retirée gardée : %v", l)
	}
}

func TestRelectureDistanteS3(t *testing.T) {
	src := preparer(t)
	maintenant := t0
	p := planificateurTest(t, src, &maintenant)
	e := lancer(t, p, 5)
	brut, err := os.ReadFile(e.Fichier)
	if err != nil {
		t.Fatal(err)
	}
	code, couper := http.StatusOK, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/seau/mirador/"+filepath.Base(e.Fichier) || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Errorf("requête : %s %s", r.Method, r.URL.Path)
		}
		if code != http.StatusOK {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, "<Error><Code>AccessDenied</Code></Error>")
			return
		}
		if couper { // coupure au milieu
			w.Header().Set("Content-Length", "999999")
			_, _ = w.Write(brut[:len(brut)/2])
			return
		}
		_, _ = w.Write(brut)
	}))
	defer srv.Close()
	r, err := PreparerSecrets(Reglages{S3: &S3{Region: "fr", Seau: "seau", Prefixe: "mirador/", CleAcces: "A", Secret: "x"}}, Reglages{}, cle)
	if err != nil {
		t.Fatal(err)
	}
	d := &destinationS3{r: *r.S3, cle: cle}
	d.r.Adresse = srv.URL
	essai := func(x RelectureDistante) RelectureDistante {
		t.Helper()
		return p.relireDistante(ctx, d, e, x)
	}
	x := essai(RelectureDistante{})
	if x.Le == 0 || x.Erreur != "" {
		t.Fatalf("copie bonne : %+v", x)
	}
	if n := time.Unix(x.Prochain, 0).Sub(maintenant); n < 29*24*time.Hour || n > 30*24*time.Hour {
		t.Errorf("prochaine relecture dans %s", n)
	}
	// Clé en écriture seule : ni bonne, ni abîmée, essayée le lendemain.
	code = http.StatusForbidden
	refus := essai(RelectureDistante{})
	if refus.Empechee != EmpecheeRefus || refus.Erreur != "" || refus.Le != 0 || p.distanteDue(refus, "a") {
		t.Errorf("refus : %+v", refus)
	}
	maintenant = maintenant.Add(24 * time.Hour)
	if !p.distanteDue(refus, "a") {
		t.Error("refus : pas réessayé le lendemain")
	}
	// Service en panne : trois soirs, puis un mois. Une copie abîmée le reste.
	code = http.StatusServiceUnavailable
	x = RelectureDistante{Le: 1, Archive: "vieille", Erreur: "abîmée"}
	for i := range 3 {
		x = essai(x)
		if x.Empechee != EmpecheeReseau || x.Erreur == "" {
			t.Fatalf("panne %d : %+v", i, x)
		}
	}
	if n := time.Unix(x.Prochain, 0).Sub(maintenant); n < 29*24*time.Hour {
		t.Errorf("après trois essais : dans %s", n)
	}
	// Coupure au milieu : la taille annoncée est bonne, le reste ne vient pas.
	code, couper = http.StatusOK, true
	e.Taille = 999999
	if x := essai(RelectureDistante{}); x.Empechee != EmpecheeReseau || x.Erreur != "" {
		t.Errorf("coupure prise pour une archive abîmée : %+v", x)
	}
	code = http.StatusNotFound
	if x := essai(RelectureDistante{}); x.Erreur == "" {
		t.Errorf("copie effacée pas vue : %+v", x)
	}
	// Horloge du serveur reculée : pas d'attente sans fin.
	maintenant = maintenant.Add(-400 * 24 * time.Hour)
	if !p.distanteDue(refus, "a") {
		t.Error("horloge reculée : plus jamais relue")
	}
}
