// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Bug n° 33 du 25/12 : VPS redémarré (ou service tué) pendant une mise à
// jour : le serveur restait arrêté, sans que rien ne le relance.

// coupure : le n-ième appel à docker est le dernier (« panic » : le service
// est tué), avant ou après que la commande a agi.
type coupure struct {
	Docker
	restant int
	apres   bool
	marche  *bool // le serveur tourne-t-il ?
}

func (c *coupure) Lancer(ctx context.Context, args ...string) (string, error) {
	c.restant--
	if c.restant == 0 && !c.apres {
		panic("coupé")
	}
	sortie, err := c.Docker.Lancer(ctx, args...)
	if err == nil && args[0] == "compose" {
		*c.marche = args[1] == "up"
	}
	if c.restant == 0 {
		panic("coupé")
	}
	return sortie, err
}

// Mise à jour coupée à CHAQUE appel de docker, avant et après son effet,
// avec une version qui démarre et une qui ne démarre pas : au passage
// suivant, le serveur tourne, le .env et la base vont ensemble, et
// l'interface ne dit plus « en cours ».
func TestRevue2512RepriseApresCoupure(t *testing.T) {
	for _, demarre := range []bool{true, false} {
		for _, apres := range []bool{false, true} {
			coupees := 0
			for n := 1; ; n++ {
				b := nouveauBanc(t)
				b.d.demarre["0.6.0"] = demarre
				b.publier(t, "0.6.0")
				b.demander(t, "0.6.0")
				marche := true
				b.h.Docker = &coupure{Docker: b.d, restant: n, apres: apres, marche: &marche}
				if !coupe(b.h) {
					break // plus d'appel n° n : tout a été essayé
				}
				coupees++
				// Machine redémarrée : même disque, nouveau processus.
				b.horloge = b.horloge.Add(2 * time.Minute)
				h := &Hote{R: b.h.R, Docker: &coupure{Docker: b.d, marche: &marche}, Maintenant: b.h.Maintenant, Dormir: b.h.Dormir, Telecharger: b.h.Telecharger}
				_ = h.Appliquer(context.Background())

				e := b.etat(t)
				env, _ := lireEnv(filepath.Join(h.R.DossierCompose, ".env"))
				v, base := valeurEnv(env, "MIRADOR_VERSION"), string(b.d.fichiers[h.R.FichierBase])
				bon := marche && (v == "0.5.0" && e.Etat == EtatEchec && strings.HasPrefix(base, "base-0.5.0") && !strings.Contains(base, "0.6.0") ||
					v == "0.6.0" && demarre && e.Etat == EtatOK && strings.Contains(base, "+0.6.0"))
				if !bon || strings.Contains(valeurEnv(env, "MIRADOR_IMAGE"), "@") != (v == "0.6.0") {
					t.Errorf("démarre=%v, coupée à l'appel %d (après=%v) : serveur en marche=%v, .env %s, base %q, état %s : %s\nappels : %q",
						demarre, n, apres, marche, v, base, e.Etat, e.Message, b.d.appels)
				}
				if _, err := os.Stat(filepath.Join(h.R.DossierSauvegardes, "en-cours.json")); err == nil {
					t.Errorf("coupée à l'appel %d : suivi pas effacé", n)
				}
				// Et plus rien ensuite.
				k := len(b.d.appels)
				if err := h.Appliquer(context.Background()); err != nil || len(b.d.appels) != k {
					t.Errorf("coupée à l'appel %d : troisième passage : %v, %q", n, err, b.d.appels[k:])
				}
			}
			if coupees < 7 {
				t.Errorf("seulement %d coupures essayées", coupees)
			}
		}
	}
}

// coupe : lance Appliquer ; vrai si le service a été « tué ».
func coupe(h *Hote) (tue bool) {
	defer func() { tue = recover() != nil }()
	_ = h.Appliquer(context.Background())
	return false
}

// suivi2512 : mise à jour vers 0.6.0 coupée pendant l'attente, .env changé.
func suivi2512(t *testing.T, b *banc) {
	t.Helper()
	b.d.demarre["0.6.0"] = false
	b.publier(t, "0.6.0")
	b.demander(t, "0.6.0")
	marche := true
	b.h.Docker = &coupure{Docker: b.d, restant: 6, apres: true, marche: &marche} // pull, stop, 3 cp, up
	if !coupe(b.h) || !strings.HasPrefix(b.d.appels[len(b.d.appels)-1], "compose up") {
		t.Fatalf("coupure ratée : %q", b.d.appels)
	}
	b.h.Docker = b.d
}

// Une mise à jour réussie n'est jamais défaite : la nouvelle version a
// démarré, même si l'horloge du VPS est fausse juste après son démarrage.
func TestRevue2512RepriseNeDefaitPas(t *testing.T) {
	b := nouveauBanc(t)
	suivi2512(t, b)
	b.d.fichiers[b.h.R.FichierBase] = []byte("base-0.6.0")
	if err := EcrireJSON(b.h.R.DossierDemande, NomPresence, Presence{Version: "0.6.0", DemarreLe: 12}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Appliquer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, _ := b.h.VersionInstallee(); v != "0.6.0" || b.etat(t).Etat != EtatOK || string(b.d.fichiers[b.h.R.FichierBase]) != "base-0.6.0" {
		t.Errorf("mise à jour défaite : version %s, base %q", v, b.d.fichiers[b.h.R.FichierBase])
	}
}

// .env changé à la main depuis la coupure : rien n'est touché.
func TestRevue2512RepriseEnvChange(t *testing.T) {
	b := nouveauBanc(t)
	suivi2512(t, b)
	env := "MIRADOR_IMAGE=ghcr.io/prohand/mirador-server:0.5.9\nMIRADOR_VERSION=0.5.9\n"
	if err := os.WriteFile(filepath.Join(b.h.R.DossierCompose, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	n := len(b.d.appels)
	if err := b.h.Appliquer(context.Background()); err == nil || len(b.d.appels) != n || b.etat(t).Etat != EtatEchec {
		t.Errorf("%v, appels %q, état %+v", err, b.d.appels[n:], b.etat(t))
	}
}

// Coupée encore et encore : le service s'arrête de recommencer.
func TestRevue2512ReprisesBornees(t *testing.T) {
	b := nouveauBanc(t)
	suivi2512(t, b)
	marche := true
	for i := 0; i < 3; i++ {
		b.h.Docker = &coupure{Docker: b.d, restant: 1, marche: &marche}
		if !coupe(b.h) {
			t.Fatalf("reprise %d : aucun appel", i+1)
		}
	}
	b.h.Docker = b.d
	n := len(b.d.appels)
	if err := b.h.Appliquer(context.Background()); err == nil || len(b.d.appels) != n {
		t.Errorf("4e reprise : %v, %q", err, b.d.appels[n:])
	}
}

// Bug n° 34 du 25/12 : compose dans /home ou /root : caché au service
// (ProtectHome), le bouton restait sans effet. Refusé par le script, et dit
// par « mirador-maj-serveur verifier ».
func TestRevue2512DossierCache(t *testing.T) {
	brut, err := os.ReadFile("../../deploy/serveur/installer-maj-serveur.sh")
	if err != nil {
		t.Fatal(err)
	}
	s := string(brut)
	i, j := strings.Index(s, "# --- début dossier_visible"), strings.Index(s, "# --- fin dossier_visible")
	if i < 0 || j < i {
		t.Fatal("dossier_visible introuvable dans le script")
	}
	if appel := strings.Index(s, "\ndossier_visible \"$DOSSIER\" || exit 1\n"); appel < 0 || appel > strings.Index(s, "Téléchargement de") {
		t.Error("dossier_visible pas appelée avant le téléchargement")
	}
	if !strings.Contains(s, "\nPathExists=/var/lib/mirador-maj-serveur/"+NomSuivi+"\n") {
		t.Error("reprise au démarrage du VPS : en-cours.json pas surveillé par l'unité .path")
	}
	lien := filepath.Join(t.TempDir(), "lien") // lui-même dans /tmp, mais la cible compte
	if err := os.Symlink("/usr", lien); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dossier string
		cache   bool
	}{{"/home/jean/mirador", true}, {"/root", true}, {"/root/mirador", true}, {"/run/user/1000/x", true}, {"/tmp/x", true},
		{"/opt/mirador", false}, {"/srv/home/mirador", false}, {"/homestead", false}, {lien, false}} {
		if g := DossierCache(c.dossier); g != c.cache {
			t.Errorf("DossierCache(%s) = %v", c.dossier, g)
		}
		if _, err := exec.LookPath("sh"); err != nil {
			continue
		}
		err := exec.Command("sh", "-c", "set -eu\n"+s[i:j]+"dossier_visible \"$1\"", "test", c.dossier).Run() // #nosec G204 -- code du dépôt
		if (err != nil) != c.cache {
			t.Errorf("script, %s : %v", c.dossier, err)
		}
	}
}
