// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
)

// SPEC § 431 : vraies pages de redis_exporter (Redis 7.2, Valkey 8.1) et de
// mongodb_exporter 0.44 (MongoDB 7.0, seul puis en groupe de copies).
func TestBasesRedisMongo(t *testing.T) {
	b := bancBases(t, func(machine, nom string, v float64, minute int) float64 {
		switch {
		case machine == "rd1" && nom == "redis_memory_used_bytes":
			return 5e7 // sur 50 Mio
		case machine == "vk1" && nom == "redis_rdb_last_bgsave_status":
			return 0
		case machine == "rd1" && nom == "redis_commands_processed_total":
			return float64(minute+10) * 600
		}
		return v
	}, map[string]string{"rd1": "redis", "rd2": "redis-copie-coupee", "vk1": "valkey", "mg1": "mongodb", "mg2": "mongodb-copie", "mg3": "mongodb-copie-seule",
		"mg5": "mongodb-arretee"})
	t0 := b.h.maintenant()
	var l []string
	par := map[string]baseSuivie{}
	for _, x := range b.c.lireBases(t.Context(), "fr", t0) {
		s := fmt.Sprintf("%s %s %s %s :", x.Machine, x.Moteur, x.Version, x.Etat)
		for _, r := range x.Raisons {
			s += " " + r.Texte + " " + r.Detail + " ;"
		}
		l = append(l, s)
		par[x.Machine] = x
	}
	voulu := `mg5 MongoDB  erreur : l'exporteur répond, pas la base : arrêtée, pleine, ou mot de passe refusé  ;
rd1 Redis 7.2.17 erreur : mémoire presque pleine : les écritures seront refusées  ;
rd2 Redis 7.2.17 erreur : copie arrêtée cache ;
vk1 Valkey 8.1.13 erreur : dernière écriture sur le disque ratée : Redis refuse alors les écritures  ;
mg3 MongoDB 7.0.50 attention : membre injoignable mongo-rs:27017 ;
mg1 MongoDB 7.0.50 ok :
mg2 MongoDB 7.0.50 ok :`
	if got := strings.Join(l, "\n"); got != voulu {
		t.Errorf("bases :\n%s", got)
	}
	if x := par["rd1"]; x.Max != 10000 || x.Connexions < 1 || x.Copies != 1 || x.Requetes < 2 || x.PartMemoire() < 95 {
		t.Errorf("rd1 : %+v", x)
	}
	if x := par["mg1"]; x.Max != 8000 || x.Connexions < 1 || x.Taille < 1e5 || x.MemMax < 1e9 || len(x.Replication) != 0 {
		t.Errorf("mg1 : %+v", x)
	}
	if x := par["mg2"]; len(x.Replication) != 1 || x.Replication[0].Arretee || x.Replication[0].Retard != 0 {
		t.Errorf("mg2 : %+v", x.Replication)
	}

	var alertees []string
	for _, r := range alertes.ReglesMirador() {
		if r.Groupe != "bases" {
			continue
		}
		ech, err := b.c.instant(t.Context(), r.Expr, t0)
		if err != nil {
			t.Fatalf("%s : %v", r.Nom, err)
		}
		for _, e := range ech {
			alertees = append(alertees, e.Etiquettes.Get("instance")+" "+r.Nom)
		}
	}
	slices.Sort(alertees)
	if got := strings.Join(alertees, ", "); got != "mg3 MembreMongoAbsent, mg5 BaseInjoignable, rd1 RedisPresquePlein, rd2 CopieRedisCoupee, vk1 RedisEcritureRatee" {
		t.Errorf("alertes : %s", got)
	}

	b.c.noterBases(t.Context(), t0)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminBases)
	pageContient(t, corps, []string{"Clés chassées, 24 h", "sans limite", "membre injoignable mongo-rs:27017", "clusterMonitor", "9121"}, []string{"Requêtes lentes, 1 h</dt>"})
}

// Retard d'une copie MongoDB : page et alerte, même calcul.
func TestRetardMongo(t *testing.T) {
	b, serie := bancMesures(t, "mg1")
	for _, x := range []struct {
		membre                  string
		etat, soi, sante, optim float64
	}{{"a:27017", 1, 0, 1, 2_000_000e3}, {"b:27017", 2, 1, 1, 1_999_100e3}} {
		for nom, v := range map[string]float64{"state": x.etat, "self": x.soi, "health": x.sante, "optimeDate": x.optim} {
			if nom == "self" && v == 0 {
				continue
			}
			serie(v, "__name__", "mongodb_members_"+nom, "instance", "mg1", "job", "mongodb", "member_idx", x.membre)
		}
	}
	serie(1, "__name__", "mongodb_up", "instance", "mg1", "job", "mongodb")
	l := b.c.lireBases(t.Context(), "fr", b.h.maintenant())
	if len(l) != 1 || len(l[0].Replication) != 1 || l[0].Replication[0].Retard != 900 || l[0].Etat != "attention" {
		t.Errorf("%+v", l)
	}
	for _, r := range alertes.ReglesMirador() {
		if r.Nom == "CopieMongoEnRetard" {
			if ech, err := b.c.instant(t.Context(), r.Expr, b.h.maintenant()); err != nil || len(ech) != 1 || ech[0].Valeur != 900 {
				t.Errorf("%v (%v)", ech, err)
			}
		}
	}
}
