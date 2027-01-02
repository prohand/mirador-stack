// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"html/template"
	"log/slog"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/cyber"
)

// Textes rangés dans des tables, traduits par le gabarit.
func TestTextesBilanTraduits(t *testing.T) {
	connu := func(l ...string) {
		t.Helper()
		for _, s := range l {
			if s == "" || !i18n.Connu(s) {
				t.Errorf("pas traduit : %q", s)
			}
		}
	}
	vus := map[string]bool{}
	for _, k := range catalogueBilan {
		connu(k.Titre, k.Rate, k.Pourquoi, k.Corriger)
		if vus[k.ID] || k.Poids < 1 || k.Poids > 3 || k.Grave && k.Poids != 3 {
			t.Errorf("contrôle %+v", k)
		}
		vus[k.ID] = true
	}
	for _, g := range cyber.GenresTraces {
		connu(titresTraces[g], aidesTraces[g], cyber.PhrasesTrace[g]+"%s")
	}
}

// Note, points graves, « C'est voulu », traces (SPEC § 512 et 513).
func TestBilanMachines(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2", "win1")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, app := b.h.maintenant(), db.Appender(t.Context())
	serie := func(v float64, de, a int, etq ...string) { // minutes avant maintenant
		for i := de; i >= a; i-- {
			if _, err := app.Append(0, labels.FromStrings(etq...), m.Add(-time.Duration(i)*time.Minute).UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
	}
	controle := func(machine, id string, v float64, detail string, de, a int) {
		serie(v, de, a, "__name__", "mirador_controle", "instance", machine, "id", id, "detail", detail)
	}
	for _, x := range []string{"droits-tmp", "droits-shadow", "maj-auto", "logs-gardes"} {
		controle("web1", x, 1, "", 50, 0)
	}
	controle("web1", "socket-docker", 0, "/run/docker.sock", 50, 0)
	controle("web1", "partage-smb1", 0, "ancien", 50, 30) // Samba retiré depuis
	controle("web2", "maj-auto", 0, "unattended-upgrades", 50, 20)
	controle("web2", "maj-auto", 1, "", 19, 0) // corrigé : le détail a changé
	controle("web2", "droits-tmp", 1, "", 50, 0)
	controle("web2", "inconnu", 0, "", 50, 0) // agent plus récent que le serveur
	serie(1, 50, 0, "__name__", "mirador_port_ecoute", "instance", "web2", "adresse", "*", "port", "6379")
	serie(1, 50, 0, "__name__", "mirador_port_ecoute", "instance", "web2", "adresse", "*", "port", "443")
	serie(1, 50, 0, "__name__", "mirador_sshd_info", "instance", "web2", "root", "no", "mot_de_passe", "oui", "mot_de_passe_vide", "non")
	serie(2, 5, 0, "__name__", "mirador_programme_suspect", "instance", "web1", "motif", "tmp", "chemin", "/tmp/.x/kworker", "conteneur", "", "compte", "www-data")
	serie(1, 5, 0, "__name__", "mirador_programme_suspect", "instance", "web1", "motif", "efface", "chemin", "/usr/sbin/nginx", "conteneur", "", "compte", "root")
	serie(1, 5, 0, "__name__", "mirador_compte_root_en_plus", "instance", "web2", "compte", "toor")
	serie(1, 5, 0, "__name__", "mirador_fichier_suid", "instance", "web2", "dossier", "/home", "fichier", "/home/bob/sh")
	serie(1, 5, 0, "__name__", "mirador_fichier_suid", "instance", "web2", "dossier", "/usr/bin", "fichier", "/usr/bin/sudo")
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	bilans := func() map[string]*bilanMachine { return b.c.bilans(t.Context(), m) }
	l := bilans()
	if len(l) != 2 {
		t.Fatalf("machines : %d", len(l))
	}
	// web1 : poids bons 2+3+2+2, plus un seul compte root (3) ; raté 3, grave.
	w := l["web1"]
	if w.Note != noteGrave || w.Rates != 1 || w.Graves != 1 || w.Bons != 5 || w.L[0].C.ID != "socket-docker" || w.L[0].Detail != "/run/docker.sock" {
		t.Errorf("web1 : %+v", w)
	}
	// web2 : bons maj-auto 2, droits-tmp 2, ssh-vide 3, ssh-root 3, vieux
	// services 2 ; ratés ssh-mdp 2, bases 3, root en plus 3 (grave).
	w = l["web2"]
	if w.Note != noteGrave || w.Rates != 3 || w.Bons != 5 || w.L[0].C.ID != "root-en-plus" || w.L[0].Detail != "toor" || w.L[1].Detail != "Redis · tcp/6379" {
		t.Errorf("web2 : %+v", w)
	}
	_, corps, _ := b.get(c, "/cybersecurity?vue=machines")
	pageContient(t, corps, []string{"Bilan de sécurité", `class="note-bilan erreur"`, "Docker ouvert à tous les comptes", "Sans note : Windows"}, []string{"inconnu"})
	_, corps, _ = b.get(c, "/cybersecurity?vue=machines&machine=web1")
	pageContient(t, corps, []string{"<code>/run/docker.sock</code>", "chmod 660", `value="bilan|web1|socket-docker"`, `value="bilan*|socket-docker"`, "Contrôles bons"}, []string{"SMB 1"})
	_, corps, _ = b.get(c, "/cybersecurity?vue=machines&machine=win1")
	pageContient(t, corps, []string{"Pas de bilan pour cette machine"}, nil)
	_, corps, _ = b.get(c, "/cybersecurity")
	pageContient(t, corps, []string{"Docker ouvert à tous les comptes", "Programmes lancés depuis un dossier temporaire", "/tmp/.x/kworker", "compte <code>www-data</code>",
		"Programmes en marche dont le fichier a disparu", "toor", "/home/bob/sh"}, []string{"/usr/bin/sudo"})

	accepter := func(cle, retour string) {
		t.Helper()
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {cle}, "texte": {"x"}, "retour": {retour}, "machine": {"web1"}})
	}
	accepter("bilan|web1|socket-docker", "bilan")
	if w = bilans()["web1"]; w.Note != 100 || w.Rates != 0 || w.Voulus != 1 {
		t.Errorf("web1 accepté : %+v", w)
	}
	// Point accepté dans « À traiter » : compte aussi dans la note.
	accepter("trace|web2|root|toor", "")
	accepter("port|web2|6379", "")
	accepter("ssh-mdp|web2", "")
	if w = bilans()["web2"]; w.Note != 100 || w.Voulus != 3 {
		t.Errorf("web2 accepté : %+v", w)
	}
	accepte, err := TracesAcceptees(t.Context(), b.db)
	if err != nil || !accepte(cyber.Trace{Machine: "web2", Genre: "root", Objet: "toor"}) || accepte(cyber.Trace{Machine: "web1", Genre: "tmp", Objet: "/tmp/.x/kworker"}) {
		t.Errorf("traces acceptées : %v", err)
	}
	accepter("bilan*|socket-docker", "bilan")
	if g := b.c.lirePointsCyber(t.Context(), m); slices.ContainsFunc(g.Groupes, func(g groupeCyber) bool {
		return g.Titre == "Docker ouvert à tous les comptes" || g.Titre == titresTraces["root"]
	}) {
		t.Error("point accepté encore montré")
	}
}

// SSH : « mot de passe vide » ne cache pas « root par mot de passe », ni dans
// la note, ni dans « À traiter », même une fois accepté (relecture du 28/12).
func TestBilanSSHDeuxPoints(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, app := b.h.maintenant(), db.Appender(t.Context())
	for _, l := range []labels.Labels{labels.FromStrings("__name__", "mirador_controle", "instance", "web1", "id", "droits-tmp"),
		labels.FromStrings("__name__", "mirador_sshd_info", "instance", "web1", "root", "yes", "mot_de_passe", "oui", "mot_de_passe_vide", "oui"),
		labels.FromStrings("__name__", "mirador_suid_ecarte", "instance", "web1", "dossier", "/home", "raison", "trop")} {
		if _, err := app.Append(0, l, m.Add(-time.Minute).UnixMilli(), 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	etat := func() string {
		s := ""
		for _, r := range b.c.bilans(t.Context(), m)["web1"].L {
			if !r.Bon && !r.Accepte {
				s += r.C.ID + " "
			}
		}
		for _, g := range b.c.lirePointsCyber(t.Context(), m).Groupes {
			for _, l := range g.Lignes {
				if l.Machine == "web1" {
					s += "| " + l.Cle + " "
				}
			}
		}
		return s
	}
	if s := etat(); s != "ssh-vide ssh-root ssh-mdp | ssh-vide|web1 | ssh-root|web1 | suid-ecarte|web1|/home " {
		t.Errorf("tout : %s", s)
	}
	b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {"ssh-vide|web1"}, "texte": {"x"}})
	if s := etat(); s != "ssh-root | ssh-root|web1 | suid-ecarte|web1|/home " {
		t.Errorf("« vide » accepté : %s", s)
	}
}

func TestNoteBilan(t *testing.T) {
	k := func(poids int, grave, bon, voulu bool) resultatBilan {
		return resultatBilan{C: &controleBilan{Poids: poids, Grave: grave}, Bon: bon, Accepte: voulu}
	}
	for _, x := range []struct {
		l    []resultatBilan
		note int
	}{
		{nil, 100},
		{[]resultatBilan{k(3, true, true, false), k(1, false, false, false)}, 75},
		{[]resultatBilan{k(3, false, true, false), k(3, false, true, false), k(3, false, true, false), k(3, true, false, false)}, 59},
		{[]resultatBilan{k(1, false, true, false), k(3, true, false, true)}, 100},
		{[]resultatBilan{k(3, true, false, false)}, 0},
	} {
		b := bilanMachine{L: x.l}
		if b.calculer(); b.Note != x.note {
			t.Errorf("%d, voulu %d", b.Note, x.note)
		}
	}
}

func TestCommandesEnCode(t *testing.T) {
	for in, voulu := range map[any]string{
		template.HTML("Faire « apt update &amp;&amp; apt upgrade »."): "Faire <code>apt update &amp;&amp; apt upgrade</code>.",
		"“chmod 660 x” <b>":       "<code>chmod 660 x</code> &lt;b&gt;",
		`Run "a && b", then "c".`: "Run <code>a &amp;&amp; b</code>, then <code>c</code>.",
		"Rien de cité":            "Rien de cité",
	} {
		if got := string(commandes(in)); got != voulu {
			t.Errorf("%v : %s", in, got)
		}
	}
}

// Coût du bilan pour 50 machines (page Cybersécurité ; SPEC § 513).
func BenchmarkBilans(b *testing.B) {
	db, err := tsdb.Open(b.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	m, app := time.Now(), db.Appender(b.Context())
	for i := range 50 {
		for _, k := range catalogueBilan {
			if k.Serveur {
				continue
			}
			for j := 60; j >= 0; j-- {
				if _, err := app.Append(0, labels.FromStrings("__name__", "mirador_controle", "instance", fmt.Sprintf("m%02d", i), "id", k.ID, "detail", ""), m.Add(-time.Duration(j)*time.Minute).UnixMilli(), float64(i%2)); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	if err := app.Commit(); err != nil {
		b.Fatal(err)
	}
	c := &Console{lecteur: alertes.NouveauLecteur(db, nil), journal: slog.New(slog.DiscardHandler)}
	b.ReportAllocs()
	for b.Loop() {
		c.cache.tout = map[string]entreeRequete{} // sans le résultat gardé 20 s
		if l := c.controlesAgent(b.Context(), m); len(l) != 50 || len(l["m07"]) != 25 {
			b.Fatal(len(l), len(l["m07"]))
		}
	}
}
