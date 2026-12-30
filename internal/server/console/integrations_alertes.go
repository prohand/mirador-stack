// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"sort"
	"strings"

	"mirador-stack/internal/server/alertes"
)

// « Qui prévient ? » (demande du 21/12, SPEC § 259.1) : sur chaque carte
// d'intégration en service, les règles d'alerte qui la surveillent, actives
// ou coupées. Une carte que rien ne surveille le dit : c'est la question
// « si ça tombe, est-ce que je serai prévenu ? ».
//
// Méthode : une règle surveille une carte si son expression lit une des
// métriques de la carte (liste ci-dessous). Les règles écrites à la main
// (page Règles, modèles de surveillance) sont donc trouvées aussi. Une
// carte « non couverte » est en plus surveillée par IntegrationEnErreur
// (série mirador_integration_etat, écrite toutes les 2 min).
//
// Coût : une lecture de la table des règles (une centaine de lignes) par
// affichage de la page, puis des recherches de texte ; aucune requête de
// métriques.

// regleLiee : une règle qui surveille une carte.
type regleLiee struct {
	Nom, Libelle, Lien string
	Active             bool
}

// metriquesCartes : morceaux d'expression qui désignent les données d'une
// carte. Les clés à préfixe (agent-, sauv-, webhook-) sont dans motsCarte.
var metriquesCartes = map[string][]string{
	"snmp":       {"ifHighSpeed", "ifOperStatus", "ifInErrors", "snmp_"},
	"syslog":     {"mirador_collecteur_certificat"},
	"bmc":        {"mirador_bmc_", `job="bmc"`},
	"proxmox":    {"mirador_pve_"},
	"vsphere":    {"mirador_invite_", "vsphere"},
	"hyperv":     {"mirador_invite_"},
	"docker":     {"node_docker"},
	"sondes":     {"mirador_sonde_"},
	"trafic-web": {"mirador_web_"},
	"bases":      {"pg_up", "mysql_up", "redis_up", "mongodb_up"}, // SPEC § 416, § 431
	"unifi":      {"unifi"},
}

// motsCarte : métriques lues par les règles qui surveillent la carte.
func motsCarte(cle string) []string {
	switch {
	case strings.HasPrefix(cle, "agent-"):
		return []string{"node_uname_info"}
	case strings.HasPrefix(cle, "sauv-"):
		return []string{"mirador_tache_", "mirador_pbs_", `job="sauvegardes_api"`, "mirador_depot_"}
	case strings.HasPrefix(cle, "pangolin"):
		return []string{"mirador_pangolin_"}
	case cle == "crowdsec":
		return []string{"mirador_crowdsec_"}
	case cle == "mail" || strings.HasPrefix(cle, "mail-"):
		// Seulement « le serveur ne répond plus » : les autres règles de la
		// messagerie (DMARC, envois…) ne préviennent pas s'il tombe (SPEC § 416).
		return []string{"mirador_mail_joignable"}
	case strings.HasPrefix(cle, "webhook-"):
		return []string{"mirador_webhook_alerte"}
	}
	return metriquesCartes[cle]
}

// noteAlerteCarte : ce qui prévient sans passer par une règle.
func noteAlerteCarte(q *req, cle string) string {
	switch {
	case strings.HasPrefix(cle, "canal-"):
		return q.T("si ce canal tombe, le canal de secours prend le relais")
	case cle == "battement":
		return q.T("c'est le service extérieur qui prévient si Mirador s'arrête")
	case cle == "ipam":
		return q.T("notification « appareil inconnu » à régler dans Réglages › IPAM")
	}
	return ""
}

// reglesDeCarte : règles qui surveillent la carte, actives d'abord.
func reglesDeCarte(k carteIntegration, rs []alertes.Regle) []regleLiee {
	mots := motsCarte(k.Cle)
	if !k.Couverte {
		mots = append(mots[:len(mots):len(mots)], "mirador_integration_etat")
	}
	var out []regleLiee
	for _, r := range rs {
		for _, m := range mots {
			if strings.Contains(r.Expr, m) {
				out = append(out, regleLiee{Nom: r.Nom, Libelle: libelleRegle(r.Nom), Lien: "/rules/edit/" + url.PathEscape(r.Nom), Active: r.Active})
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Active && !out[j].Active })
	return out
}

// alerteCarte : résumé affiché sur la carte.
type alerteCarte struct {
	Actives  []regleLiee // les 3 premières
	NbPlus   int         // actives au-delà de 3
	Coupees  []regleLiee
	Note     string
	Personne bool // aucune règle active et aucune note : rien ne prévient
}

func resumerAlertes(q *req, k carteIntegration, rs []alertes.Regle) alerteCarte {
	var a alerteCarte
	for _, r := range reglesDeCarte(k, rs) {
		switch {
		case !r.Active:
			a.Coupees = append(a.Coupees, r)
		case len(a.Actives) < 3:
			a.Actives = append(a.Actives, r)
		default:
			a.NbPlus++
		}
	}
	a.Note = noteAlerteCarte(q, k.Cle)
	a.Personne = len(a.Actives) == 0 && a.Note == ""
	return a
}
