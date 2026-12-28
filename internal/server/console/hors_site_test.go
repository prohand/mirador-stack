// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/taches"
)

// SPEC § 497 : ailleurs d'après les sites, puis d'après le choix ; un S3
// n'est jamais ailleurs tout seul ; machine renommée ; rapport.
func TestHorsSite(t *testing.T) {
	b, serie := bancMesures(t, "pve1", "pbs1", "pbs2", "web1")
	m := b.h.maintenant()
	for nom, site := range map[string]string{"pve1": "paris", "pbs1": "paris", "pbs2": "lyon", "web1": "paris"} {
		b.executer(t, `UPDATE machines SET site = ? WHERE nom = ?`, site, nom)
	}
	for id, nom := range map[string]string{"100": "base", "101": "fichiers", "102": "vieille", "103": "nuage"} {
		serie(1, "__name__", "mirador_pve_invite_info", "instance", "pve1", "id", id, "type", "qemu", "nom", nom)
	}
	groupe := func(pbs, ds, g string, age time.Duration) {
		serie(float64(m.Add(-age).Unix()), "__name__", "mirador_pbs_groupe_derniere_timestamp_seconds", "instance", pbs, "datastore", ds, "groupe", g)
	}
	groupe("pbs1", "local", "vm/100", time.Hour)
	groupe("pbs2", "loin", "vm/100", 30*time.Hour)
	groupe("pbs1", "local", "vm/101", time.Hour)
	groupe("pbs2", "loin", "vm/102", 9*24*time.Hour)
	groupe("pbs1", "local", "vm/102", time.Hour)
	groupe("pbs2", "s3", "vm/103", time.Hour)
	for _, ty := range []string{"total", "libre"} {
		serie(1e12, "__name__", "mirador_pbs_datastore_octets", "instance", "pbs2", "datastore", "s3", "type", ty)
	}
	serie(1, "__name__", "mirador_pbs_datastore_s3", "instance", "pbs2", "datastore", "s3")

	// restic sur web1 : dernière fois ratée, la précédente réussie.
	fin := float64(m.Add(-2 * time.Hour).Unix())
	serie(fin, "__name__", "mirador_tache_fin_timestamp_seconds", "instance", "web1", "source", "systemd", "tache", "restic-web")
	serie(1, "__name__", "mirador_tache_code", "instance", "web1", "source", "systemd", "tache", "restic-web")
	if err := taches.Suivre(t.Context(), b.db, taches.Tache{Source: "systemd", Machine: "web1", Nom: "restic-web", Marge: time.Hour, Gravite: "warning"}, m.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	b.executer(t, `INSERT INTO taches_executions(cle, fin, debut, code) VALUES ('web1|systemd|restic-web', ?, 0, 0)`, m.Add(-26*time.Hour).Unix())

	// Deux vzdump : l'un remplit pbs1, l'autre va sur un partage à part.
	for _, x := range [][2]string{{"vzdump", "pbs-local"}, {"vzdump-nfs", "nfs-loin"}} {
		age := map[string]time.Duration{"vzdump": time.Hour, "vzdump-nfs": 3 * time.Hour}[x[0]]
		tache := func(nom string, v float64, etq ...string) {
			serie(v, append([]string{"__name__", nom, "instance", "pve1", "source", "pve", "tache", x[0]}, etq...)...)
		}
		tache("mirador_tache_debut_timestamp_seconds", float64(m.Add(-age-20*time.Minute).Unix()))
		tache("mirador_tache_fin_timestamp_seconds", float64(m.Add(-age+10*time.Minute).Unix()))
		tache("mirador_tache_code", 0)
		tache("mirador_tache_info", 1, "stockage", x[1])
		tache("mirador_tache_vm", 1, "vm", "101", "nom", "fichiers", "type", "qemu")
	}

	c, _ := b.premierAdmin("admin", mdpAdmin)
	vue := func() (vueHorsSite, map[string]ligneHorsSite, string) {
		t.Helper()
		q := &req{r: httptest.NewRequest("GET", "/backups", nil), t: m, l: i18n.FR}
		v := b.c.donneesVueSauvegardes(q).HorsSite
		out := map[string]ligneHorsSite{}
		for _, l := range v.Lignes {
			out[l.Nom] = l
		}
		_, corps, _ := b.get(c, "/backups")
		_, corps, _ = strings.Cut(corps, `data-panneau-onglet="hors-site"`)
		corps, _, _ = strings.Cut(corps, `data-panneau-onglet="stockage"`)
		return v, out, corps
	}
	v, l, corps := vue()
	if !v.Active || v.Total != 5 || v.Sans != 3 || v.Vieux != 1 {
		t.Errorf("chiffres : %+v", v)
	}
	if x := l["base"]; x.Classe != "ok" || x.SurPlace != 1 || len(x.Ou) != 1 || x.Ou[0] != "pbs2 / loin" {
		t.Errorf("base : %+v", x)
	}
	if l["vieille"].Etat != "copie ailleurs ancienne" || l["nuage"].Classe == "ok" || l["web1"].Classe == "ok" {
		t.Errorf("lignes : %+v", l)
	}
	pageContient(t, corps, []string{"1 / 5", "pbs1 / local", `ok">ailleurs</span>`, "copie ailleurs ancienne"}, nil)

	poster := func(cle, lieu string) {
		b.post(c, "/backups", url.Values{"csrf": {b.csrf(c, "/backups")}, "action": {"lieu"}, "cle": {cle}, "lieu": {lieu}})
	}
	poster("pbs2|pbs|s3", "ailleurs")
	poster("web1|systemd|restic-web", "ailleurs")
	poster("pbs2|pbs|loin", "n'importe quoi")
	poster("pve1|pve-stockage|nfs-loin", "ailleurs")
	_, l, _ = vue()
	if l["nuage"].Classe != "ok" || l["web1"].Classe != "ok" || m.Sub(l["web1"].Le).Round(time.Hour) != 26*time.Hour {
		t.Errorf("après le choix : %+v", l)
	}
	if x := l["fichiers"]; x.Classe != "ok" || len(x.Ou) != 1 || !strings.Contains(x.Ou[0], "nfs-loin") || strings.Contains(corps, "pbs-local (") {
		t.Errorf("second stockage Proxmox : %+v", x)
	}
	poster("pve1|pve-stockage|nfs-loin", "")
	if s := b.c.texteRapportSauv(t.Context(), m); !strings.Contains(s, "hors du site") || !strings.Contains(s, "fichiers") {
		t.Errorf("rapport : %s", s)
	}
	if err := flotte.Renommer(t.Context(), b.db, "web1", "srv1", "admin", m); err != nil {
		t.Fatal(err)
	}
	if cv := b.c.lireCouverture(t.Context()); cv.Lieux["srv1|systemd|restic-web"] != "ailleurs" || len(cv.Lieux) != 2 {
		t.Errorf("machine renommée : %v", cv.Lieux)
	}
	// Tout sur place : rien n'est compté comme manquant.
	poster("srv1|systemd|restic-web", "")
	poster("pbs2|pbs|s3", "")
	poster("pbs2|pbs|loin", "surplace")
	if v, _, corps = vue(); v.Active || v.AVoir() != 0 || !strings.Contains(corps, "Aucun endroit ailleurs connu") {
		t.Errorf("sans endroit ailleurs : %+v", v)
	}
}
