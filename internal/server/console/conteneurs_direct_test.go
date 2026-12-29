// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bufio"
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
	"mirador-stack/internal/server/flotte"
)

// SPEC § 526 : flux de la page Conteneurs.
func TestConteneursDirect(t *testing.T) {
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.c.opt.Direct = hub
	const conteneur = "node_docker_container_running"
	serie := func(machine, nom string) serieTest {
		return serieTest{[]string{"__name__", conteneur, "instance", machine, "name", nom, "project", "", "state", "running", "restart_policy", "always"}, constante(1)}
	}
	b.metriquesSimulees(t, []serieTest{serie("web1", "appli"), serie("vieille", "cache")})
	b.machinesApprouvees(t, "web1", "vieille")
	for _, q := range []string{`UPDATE machines SET version_agent = '0.52.0', capacites = 'surveillance,direct'`, `UPDATE machines SET version_agent = '0.51.0' WHERE nom = 'vieille'`} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, _ := b.get(b.client(), cheminConteneursDirect+"?m=web1"); code == http.StatusOK {
		t.Fatal("flux sans connexion")
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, page, _ := b.get(cl, "/containers")
	if !strings.Contains(page, `data-ct-direct="web1 "`) || !strings.Contains(page, `data-ct-cle="web1/appli"`) {
		t.Error("page : machine en direct absente, ou agent trop ancien proposé")
	}
	if code, _, _ := b.get(cl, cheminConteneursDirect+"?m=vieille&m=inconnue"); code != http.StatusConflict {
		t.Errorf("agent trop ancien : %d", code)
	}
	resp, err := cl.Get(b.srv.URL + cheminConteneursDirect + "?m=web1&m=vieille")
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("flux : %v %v", err, resp)
	}
	defer resp.Body.Close()
	var id, vieille int64
	_ = b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'web1'`).Scan(&id)
	_ = b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'vieille'`).Scan(&vieille)
	lu := bufio.NewReader(resp.Body)
	if _, err := lu.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if hub.NbAbonnes() != 1 || !protocole.LireModeConteneurs(hub.Mode(id)) || hub.Reste(vieille) != 0 {
		t.Fatalf("abonnement : %d, mode %q", hub.NbAbonnes(), hub.Mode(id))
	}
	hub.Recevoir(id, protocole.Direct{T: b.h.maintenant().UnixMilli(), Reseau: true, Conteneurs: []protocole.ConteneurDirect{{Nom: "appli", CPU: 12.5, Memoire: 1 << 20}}})
	if e := lireEvenement(t, lu); e != `point [{"m":"web1","c":[["appli",12.5,1048576]]}]` {
		t.Errorf("relevé : %s", e)
	}
}

func TestSaitDirectConteneurs(t *testing.T) {
	for v, attendu := range map[string]bool{"0.52.0": true, "0.51.9": false, "1.0.0": true, "dev": true, "": false, "0.9.0": false} {
		m := flotte.InfoMachine{Statut: "approuvee", Type: "agent", Version: v, Capacites: "direct"}
		if saitDirectConteneurs(m) != attendu {
			t.Errorf("version %q : %v", v, !attendu)
		}
		if m.Capacites = ""; saitDirectConteneurs(m) {
			t.Errorf("version %q sans le direct", v)
		}
	}
}
