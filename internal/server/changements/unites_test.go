// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	installagent "mirador-stack/deploy/agent"
	installcollecteur "mirador-stack/deploy/collecteur"
	"mirador-stack/internal/server/base"
)

func empreinteTest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// Le texte calculé est exactement celui que bash écrit.
func TestUnitesCommeBash(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash absent")
	}
	for _, u := range unitesMirador {
		script := string(installagent.Script)
		if u.collecteur {
			script = string(installcollecteur.Script)
		}
		i := strings.Index(script, "\n"+u.fonction+"() {")
		if i < 0 {
			t.Errorf("%s : fonction %s absente du script", u.fichier, u.fonction)
			continue
		}
		f := script[i:]
		f = f[:strings.Index(f, "\nEOF\n}\n")+len("\nEOF\n}\n")]
		var sortie bytes.Buffer
		c := exec.Command(bash, "-c", "VARLIB=/var/lib/mirador-agent\n"+f+u.fonction)
		c.Stdout = &sortie
		if err := c.Run(); err != nil {
			t.Fatal(err)
		}
		if sortie.Len() < 100 || sortie.String() != texteUnite(script, u.fonction) {
			t.Errorf("%s : texte différent de celui de bash", u.fichier)
		}
		if !unitesOfficielles()["/etc/systemd/system/"+u.fichier+"|"+empreinteTest(sortie.String())] {
			t.Errorf("%s : empreinte non reconnue", u.fichier)
		}
	}
	// Variable inconnue ou texte introuvable : rien n'est reconnu.
	for _, s := range []string{"\nf() {\n  cat <<EOF\na=$AUTRE\nEOF\n}\n", "\nf() {\n  cat <<EOF\na\n", "rien"} {
		if g := texteUnite(s, "f"); g != "" {
			t.Errorf("%q", g)
		}
	}
}

// SPEC § 448 : l'installation relancée ne donne plus d'alerte ; un fichier
// touché, ajouté à côté ou supprimé, si.
func TestUnitesMirador(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	const eTac, eLues = `max by (instance, fichier, empreinte) (timestamp(mirador_tache_systeme))`, `max by (instance) (mirador_taches_systeme_lues)`
	const root, chemin = "/etc/systemd/system/mirador-agent-root.service", "/etc/systemd/system/mirador-agent-root.path"
	officielle := texteUnite(string(installagent.Script), "unite_root")
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	l := fauxLecteur{eBoot: {ech(float64(t0.Add(-48*time.Hour).Unix()), "instance", "web1")}, eLues: {ech(1, "instance", "web1")}}
	det := &Detecteur{DB: db, Lecteur: l}
	n := 0
	tour := func(taches, agent int, fichiers ...[2]string) {
		t.Helper()
		n++
		l[eTac] = nil
		for _, f := range fichiers {
			l[eTac] = append(l[eTac], ech(float64(n), "instance", "web1", "fichier", f[0], "empreinte", f[1]))
		}
		if err := det.Tour(ctx, t0.Add(time.Duration(n)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		a, _ := ListerType(ctx, db, Tache, t0, 50)
		b, _ := ListerType(ctx, db, Agent, t0, 50)
		if len(a) != taches || len(b) != agent {
			t.Fatalf("tour %d : tâches %v, agent %v", n, a, b)
		}
	}
	crontab := [2]string{"/etc/crontab", "aa"}
	tour(0, 0, crontab, [2]string{root, "ancienne"})
	tour(0, 1, crontab, [2]string{root, empreinteTest(officielle)}) // script relancé
	tour(0, 2, crontab, [2]string{root, empreinteTest(officielle)}, [2]string{chemin, empreinteTest(texteUnite(string(installagent.Script), "chemin_root"))})
	porte := strings.Replace(officielle, "ExecStart=", "ExecStartPre=/tmp/porte\nExecStart=", 1)
	tour(2, 2, crontab, [2]string{root, empreinteTest(porte)})                                                                                                                 // contenu changé, et .path supprimé
	tour(3, 2, crontab, [2]string{root, empreinteTest(porte)}, [2]string{root + ".d/x.conf", "bb"})                                                                            // complément posé
	tour(4, 2, crontab, [2]string{root, empreinteTest(porte)}, [2]string{root + ".d/x.conf", "bb"}, [2]string{"/etc/systemd/system/autre.service", empreinteTest(officielle)}) // autre nom
}
