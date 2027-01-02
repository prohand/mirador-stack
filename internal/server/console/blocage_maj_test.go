// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestScriptBlocageSeMetAJour (SPEC § 616) : le vrai script prend la version
// posée par l'assistant root si elle est plus récente, après l'avoir essayée.
func TestScriptBlocageSeMetAJour(t *testing.T) {
	var mu sync.Mutex
	var versions []string // version dite à chaque lecture
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		versions = append(versions, r.URL.Query().Get("v"))
		mu.Unlock()
		_, _ = w.Write([]byte("198.51.100.7\n"))
	}))
	defer srv.Close()
	uid := strconv.Itoa(os.Getuid())
	for _, x := range []struct {
		nom      string
		version  string // de la version posée
		change   func(s string) string
		droits   os.FileMode
		dossier  os.FileMode
		lien     bool
		rate     string // commande qui échoue pendant la mise à jour
		remplace bool
		dites    string
		sortie   string
	}{
		{nom: "plus récente", version: "7", remplace: true, dites: "7", sortie: "script mis à jour, version 6 → 7"},
		{nom: "à deux chiffres", version: "12", remplace: true, dites: "12", sortie: "version 6 → 12"},
		{nom: "la même", version: "6", dites: "6"},
		{nom: "plus ancienne", version: "5", dites: "6"},
		{nom: "sans version", version: "x", dites: "6"},
		{nom: "abîmée", version: "7", change: func(s string) string { return s[:len(s)-60] }, dites: "6", sortie: "essayée sans succès, la version 6 reste"},
		{nom: "qui échoue", version: "7", change: func(s string) string { return strings.Replace(s, "set -eu\n", "set -eu\nexit 3\n", 1) }, dites: "6",
			sortie: "essayée sans succès, la version 6 reste"},
		{nom: "modifiable par tous", version: "7", droits: 0o666, dites: "6", sortie: "modifiable par un autre que root"},
		{nom: "dossier modifiable par le groupe", version: "7", dossier: 0o775, dites: "6", sortie: "modifiable par un autre que root"},
		{nom: "un lien", version: "7", lien: true, dites: "6", sortie: "modifiable par un autre que root"},
		{nom: "copie impossible", version: "7", rate: "cp", dites: "6", sortie: "disque plein"},
		// Essayée avec succès, mais pas installée : la liste est à jour quand même.
		{nom: "pas installée", version: "7", rate: "install", dites: "7", sortie: "version 7 pas installée"},
	} {
		t.Run(x.nom, func(t *testing.T) {
			b := nouveauBancScript(t)
			pose := filepath.Join(b.d, "agent", "mirador-blocage.sh")
			s := b.lire("script.sh")
			for _, r := range [][2]string{{"NOUVEAU=/usr/local/lib/mirador-agent/mirador-blocage.sh", "NOUVEAU=" + pose}, {"-user 0 ", "-user " + uid + " "}} {
				if !strings.Contains(s, r[0]) {
					t.Fatalf("%q absent du script", r[0])
				}
				s = strings.Replace(s, r[0], r[1], 1)
			}
			b.ecrire("mirador-blocage", s)
			b.ecrire("url", srv.URL+"/blocklist/JETON.txt\n")
			nouveau := strings.Replace(s, "\nVERSION=6 ", "\nVERSION="+x.version+" ", 1)
			if x.version != "6" && nouveau == s {
				t.Fatal("VERSION=6 absent du script")
			}
			if x.change != nil {
				nouveau = x.change(nouveau)
			}
			fichier := "agent/mirador-blocage.sh"
			if x.lien {
				fichier = "agent/ailleurs.sh"
			}
			b.ecrire(fichier, nouveau)
			if x.lien {
				if err := os.Symlink(filepath.Join(b.d, fichier), pose); err != nil {
					t.Fatal(err)
				}
			}
			if x.droits != 0 {
				if err := os.Chmod(pose, x.droits); err != nil {
					t.Fatal(err)
				}
			}
			if x.dossier != 0 {
				if err := os.Chmod(filepath.Dir(pose), x.dossier); err != nil {
					t.Fatal(err)
				}
			}
			if x.rate != "" {
				b.ecrire("bin/"+x.rate, "#!/bin/sh\necho 'disque plein' >&2\nexit 1\n")
			}
			versions = nil
			sortie, err := b.lancer(srv, "mirador-blocage", "--appliquer")
			if err != nil || !strings.Contains(b.lire("regles"), "198.51.100.7") {
				t.Fatalf("la liste doit être appliquée dans tous les cas : %v\n%s", err, sortie)
			}
			if d := strings.Join(versions, " "); d != x.dites {
				t.Errorf("lectures en version %q, %q attendue\n%s", d, x.dites, sortie)
			}
			veut := s
			if x.remplace {
				veut = nouveau
			}
			if b.lire("mirador-blocage") != veut {
				t.Errorf("remplacé : %v, attendu %v", !x.remplace, x.remplace)
			}
			if x.sortie == "" && strings.Count(sortie, "\n") != 1 || !strings.Contains(sortie, x.sortie) {
				t.Errorf("sortie : %s", sortie)
			}
			if _, err := os.Stat(filepath.Join(b.d, "mirador-blocage.nouveau")); err == nil {
				t.Error("fichier de travail laissé")
			}
			if !x.remplace {
				return
			}
			// Passage suivant : la nouvelle version lit seule, sans se reprendre.
			versions = nil
			if sortie, err := b.lancer(srv, "mirador-blocage", "--appliquer"); err != nil || len(versions) != 1 || strings.Contains(sortie, "mis à jour") {
				t.Errorf("second passage : %v %v\n%s", versions, err, sortie)
			}
		})
	}
}

// Version écrite dans « Qui lit la liste » : seulement celle que le script a
// dite lui-même (à partir de la 3) ; en dessous, elle est devinée.
func TestVersionMontree(t *testing.T) {
	for v, veut := range map[int]int{0: 0, 1: 0, 2: 0, 3: 3, 6: 6} {
		if n := versionDite(v); n != veut {
			t.Errorf("version %d : %d montrée, %d attendue", v, n, veut)
		}
	}
}
