// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPlaceMachine(t *testing.T) {
	b, serie := bancMesures(t, "vps", "autre")
	t0 := b.h.maintenant()
	releve := func(ilya time.Duration, lignes map[string]float64) {
		b.h.avancer(t0.Add(-ilya).Sub(b.h.maintenant()))
		s := func(v float64, nom string, etq ...string) {
			serie(v, append([]string{"__name__", nom, "instance", "vps", "job", "node"}, etq...)...)
		}
		s(float64(t0.Add(-ilya).Unix()), "mirador_place_lecture_timestamp_seconds")
		s(50<<30, "mirador_place_occupe_octets", "montage", "/")
		for chemin, go_ := range lignes {
			genre := "dossier"
			if strings.HasSuffix(chemin, ".log") {
				genre = "fichier"
			}
			conteneur := ""
			if strings.Contains(chemin, "/containers/") {
				conteneur = "traefik"
			}
			s(go_*(1<<30), "mirador_place_octets", "montage", "/", "chemin", chemin, "genre", genre, "conteneur", conteneur)
		}
	}
	releve(7*24*time.Hour, map[string]float64{"/opt": 5, "/var/lib/docker": 20})
	releve(24*time.Hour, map[string]float64{"/opt": 10, "/opt/pangolin/logs": 8, "/var/lib/docker": 20})
	releve(0, map[string]float64{"/opt": 16, "/opt/pangolin/logs": 13.5, "/opt/pangolin/logs/access.log": 13, "/var/lib/docker": 20,
		"/var/lib/docker/containers/abc": 2, "/srv/<b>x": 1})
	b.h.avancer(0)

	v := b.c.placeDe(t.Context(), &req{t: b.h.maintenant()}, "vps", []resumeAlerte{{Regle: "DisqueFaible"}})
	if v == nil || len(v.Montages) != 1 || !v.Ouvrir {
		t.Fatalf("%+v", v)
	}
	texte := ""
	for _, x := range v.Montages[0].Lignes {
		texte += fmt.Sprintf("%s|%s|%d|%s|%s|%v\n", x.Debut, x.Fin, x.Part, ecartTaille(x.Jour), ecartTaille(x.Semaine), x.Nouveau)
	}
	if texte != `|/var/lib/docker|40|=|=|false
/var/lib/docker|/containers/abc|4|—|—|true
|/opt|32|+6,0 Go|+11,0 Go|false
/opt|/pangolin/logs|27|+5,5 Go|—|false
/opt/pangolin/logs|/access.log|26|—|—|true
|/srv/<b>x|2|—|—|true
` {
		t.Errorf("lignes :\n%s", texte)
	}
	if h := v.Montages[0].Hausse; h == nil || h.Chemin != "/opt/pangolin/logs" {
		t.Errorf("hausse : %+v", h)
	}
	if b.c.placeDe(t.Context(), &req{t: b.h.maintenant()}, "autre", nil) != nil {
		t.Error("bloc montré sans mesure")
	}

	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/machines/vps")
	pageContient(t, corps, []string{`id="place"`, "A le plus grossi depuis hier", "conteneur traefik", "&lt;b&gt;x", "5,5 Go"}, []string{"<b>x", "lecture pas finie"})
	// L'alerte de disque y mène ; pas celle d'une machine sans ce détail.
	for m, veut := range map[string]bool{"vps": true, "autre": false} {
		r, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('DisqueFaible', ?1, 'warning', 'active', ?2, ?2)`,
			`{"instance":"`+m+`","mountpoint":"/"}`, b.h.maintenant().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		_, p, _ := b.get(c, fmt.Sprintf("/alerts/%d", id))
		if strings.Contains(p, `href="/machines/`+m+`#place"`) != veut {
			t.Errorf("%s : lien vers la place %v attendu", m, veut)
		}
	}
}
