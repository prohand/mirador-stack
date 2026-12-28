// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/racine"
)

// Fichiers choisis, traces et bilan : de l'assistant root aux métriques
// (SPEC § 511 à 513).
func TestRacineTraces(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "root.json")
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if err := racine.Ecrire(chemin, &racine.Resultat{Version: "test", Horodatage: t0, Securite: &racine.Securite{
		SystemeLu: true,
		Choisis: []racine.DossierChoisi{{Chemin: "/etc/nginx", Fichiers: []racine.FichierSensible{{Chemin: "/etc/nginx/nginx.conf", Empreinte: "aa"}}},
			{Chemin: "/srv/gros", Ecarte: "trop"}},
		Controles: []racine.Controle{{ID: "droits-tmp", Bon: true}, {ID: "depots", Detail: "/etc/apt/sources.list"}},
		Traces: &racine.Traces{
			Programmes: []racine.ProgrammeSuspect{{Motif: "tmp", Chemin: "/tmp/x", Compte: "bob", Nombre: 2}},
			Refus:      3, Preload: []string{"/lib/x.so"}, UID0: []string{"toor"},
			Suid:     []racine.DossierLu{{Chemin: "/usr/bin", Suid: []string{"/usr/bin/sudo"}}, {Chemin: "/tmp"}},
			SuidLent: []racine.DossierLu{{Chemin: "/opt", Suid: []string{"/opt/a"}}}},
	}}); err != nil {
		t.Fatal(err)
	}
	r := NewRacine(chemin)
	r.maintenant = func() time.Time { return t0.Add(time.Minute) }
	p := collecter(t, r)
	for k, v := range map[string]float64{
		"mirador_fichiers_systeme_lus":                                                         1,
		"mirador_dossiers_lus":                                                                 1,
		"mirador_dossier_suivi|genre=choisi|dossier=/etc/nginx":                                1,
		"mirador_dossier_suivi|genre=suid|dossier=/usr/bin":                                    1,
		"mirador_dossier_suivi|genre=suid|dossier=/tmp":                                        0,
		"mirador_dossier_suivi|genre=suid|dossier=/opt":                                        1,
		"mirador_dossier_ecarte|dossier=/srv/gros|raison=trop":                                 1,
		"mirador_fichier_choisi|dossier=/etc/nginx|fichier=/etc/nginx/nginx.conf|empreinte=aa": 1,
		"mirador_fichier_suid|dossier=/usr/bin|fichier=/usr/bin/sudo":                          1,
		"mirador_programme_suspect|motif=tmp|chemin=/tmp/x|conteneur=|compte=bob":              2,
		"mirador_programmes_refus":                                                             3,
		"mirador_bibliotheque_forcee|fichier=/lib/x.so":                                        1,
		"mirador_compte_root_en_plus|compte=toor":                                              1,
		"mirador_controle|id=droits-tmp|detail=":                                               1,
		"mirador_controle|id=depots|detail=/etc/apt/sources.list":                              0,
	} {
		if x, ok := p[k]; !ok || x != v {
			t.Errorf("%s : %v (là : %v), voulu %v", k, x, ok, v)
		}
	}
}
