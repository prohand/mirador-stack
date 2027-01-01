// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/webtrafic"
	"mirador-stack/internal/server/traficweb"
)

// Trafic web, lot 4 (SPEC § 219.14) : format personnalisé par source,
// pages de métriques de repli, aide « à compléter ».

// exprTWReplis : état des pages de métriques (dernières 5 min).
const exprTWReplis = `max by (instance, serveur, adresse, etat) (last_over_time(mirador_web_repli_info[5m]))`

// aideTW : réglage conseillé d'un serveur web (lignes à copier).
type aideTW struct {
	Texte  string   // ce qui manque
	Lignes []string // configuration (jamais traduite)
	Repli  string   // page de métriques possible (texte), vide sinon
	Ou     string   // où mettre ces lignes (SPEC § 446)
	Ecart  string   // format saisi que les lignes reçues ne suivent pas
}

// lignesAideTW : réglage du journal par serveur. Chaque format est
// reconnu d'office par l'agent : rien à saisir dans « Format » ensuite.
var lignesAideTW = map[string][]string{
	"nginx": {
		`log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host app="$upstream_response_time" entete="$upstream_header_time"';`,
		`access_log /var/log/nginx/access.log mirador;`,
	},
	"apache": {
		`LogFormat "%h %l %u %t \"%r\" %>s %O \"%{Referer}i\" \"%{User-Agent}i\" %D %v" mirador`,
		`CustomLog ${APACHE_LOG_DIR}/access.log mirador`,
	},
	"traefik": {
		`accessLog:`,
		`  format: json`,
		`  fields:`,
		`    headers:`,
		`      names:`,
		`        User-Agent: keep`,
	},
	"caddy": {
		`log {`,
		`	output stdout`,
		`	format json`,
		`}`,
	},
	"haproxy": {
		`option httplog`,
		`http-request capture req.hdr(Host) len 64`,
	},
}

// lignesMailcowTW : nginx de mailcow (SPEC § 446). Son journal est réglé
// dans chaque site : un fichier de plus compterait chaque requête deux fois,
// et le format doit être déclaré avant les sites. Il faut donc changer ses
// deux modèles, relus à chaque démarrage du conteneur. nginx.conf.j2 a aussi
// ses propres journaux : serveurs internes 8081, 9081 et 9082 (SPEC § 461).
var lignesMailcowTW = []string{
	`cd /opt/mailcow-dockerized/data/conf/nginx/templates`,
	`grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'`,
	`    ` + lignesAideTW["nginx"][0],
	`FIN`,
	`sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2`,
	`cd /opt/mailcow-dockerized && docker compose restart nginx-mailcow`,
	`docker compose exec nginx-mailcow nginx -t`,
}

// aideSourceTW : aide montrée sous une source illisible, au format refusé,
// ou dont le journal n'a ni durée ni nom de site. nil : rien à compléter.
func aideSourceTW(q *req, s sourceTW) *aideTW {
	sv := s.CleServeur
	if sv == "npm" {
		sv = "nginx"
	}
	lignes := lignesAideTW[sv]
	var texte string
	switch {
	case s.Etat == "format":
		texte = q.T("Le format saisi est refusé (voir le journal de l'agent) : le corriger, ou régler le journal comme ci-dessous et vider le champ.")
	case s.Etat == "illisible":
		texte = q.T("Format non reconnu. Régler le journal ainsi (reconnu d'office), ou saisir son format plus bas.")
	case s.Etat != "lu" || s.CleServeur == "haproxy" && s.Format == "haproxy_tcp":
		return nil
	case !s.Duree && !s.Hote:
		texte = q.T("Journal sans temps de réponse ni nom du site. Pour les avoir, régler le journal ainsi :")
	case !s.Duree:
		texte = q.T("Journal sans temps de réponse. Pour l'avoir, régler le journal ainsi :")
	case !s.Hote:
		texte = q.T("Journal sans nom du site : tout est compté dans « - ». Pour séparer les sites, régler le journal ainsi :")
	default:
		return nil
	}
	if s.CleServeur == "npm" {
		// NPM : journaux par hôte, format fixe déjà reconnu.
		lignes = nil
	}
	a := &aideTW{Texte: texte, Lignes: lignes}
	switch {
	case len(lignes) == 0:
	case sv == "nginx" && strings.HasPrefix(s.Source, "docker:") && strings.Contains(s.Source, "nginx-mailcow"):
		a.Lignes = lignesMailcowTW
		a.Ou = q.T("Commandes à lancer sur la machine de mailcow (adapter le dossier s'il est ailleurs). Pour revenir en arrière : « git checkout data/conf/nginx/templates » (supprime aussi vos autres changements dans ce dossier), puis redémarrer nginx-mailcow.")
	default:
		a.Ou = q.T("Ces lignes vont dans la configuration du serveur web, puis le recharger : Mirador ne la change pas.")
	}
	if s.FormatPerso != "" && s.Etat == "lu" && s.Format != webtrafic.FormatPerso {
		a.Ecart = q.T("Le format saisi ne sert pas : les lignes reçues sont encore dans l'ancien format. Le saisir ici ne change pas le journal du serveur web.")
	}
	switch sv {
	case "traefik":
		a.Repli = q.T("Sans journal lisible : page de métriques de Traefik (--metrics.prometheus=true, --metrics.prometheus.addRoutersLabels=true), à déclarer plus bas.")
	case "caddy":
		a.Repli = q.T("Sans journal lisible : page de métriques de Caddy (http://127.0.0.1:2019/metrics, option « metrics { per_host } » pour séparer les sites), à déclarer plus bas.")
	case "nginx":
		a.Repli = q.T("Sans journal lisible : page stub_status de nginx (nombre total de requêtes seulement), à déclarer plus bas.")
	}
	return a
}

// repliTW : page de métriques d'une machine.
type repliTW struct {
	Serveur, NomServeur, Adresse string
	Etat, Texte                  string
}

func texteEtatRepliTW(q *req, etat string) string {
	switch etat {
	case webtrafic.RepliLu:
		return q.T("lue : trafic compté depuis les métriques")
	case webtrafic.RepliInutile:
		return q.T("pas lue : le journal de ce serveur est lu")
	case webtrafic.RepliAttente:
		return q.T("en attente")
	case webtrafic.RepliInjoignable:
		return q.T("injoignable (adresse, port, ou page non activée)")
	case webtrafic.RepliIllisible:
		return q.T("page sans les métriques attendues")
	case webtrafic.RepliTropGrand:
		return q.T("page trop grande (plus de 4 Mo)")
	case "":
		return q.T("pas encore reçue de l'agent")
	}
	return etat
}

// completerSourcesTW : formats saisis, aide, pages de repli (après la
// lecture des sources par sourcesTW).
func (c *Console) completerSourcesTW(ctx context.Context, q *req, reg traficweb.Reglages, par map[string]*machineTW,
	machine func(string) *machineTW, ids map[string]int64) {
	etats := map[string]string{}
	if es, err := c.instant(ctx, exprTWReplis, q.t); err == nil {
		for _, e := range es {
			etats[e.Etiquettes.Get("instance")+"\x00"+e.Etiquettes.Get("serveur")+"\x00"+e.Etiquettes.Get("adresse")] = e.Etiquettes.Get("etat")
		}
	}
	for nom, id := range ids {
		if len(reg.ReplisDe(id)) > 0 || len(reg.FormatsDe(id)) > 0 {
			machine(nom)
		}
	}
	for _, m := range par {
		formats := reg.FormatsDe(m.ID)
		for src := range formats {
			if !slices.ContainsFunc(m.Sources, func(s sourceTW) bool { return s.Source == src }) {
				m.Sources = append(m.Sources, sourceTW{Source: src, Etat: "attente", Suivi: true})
			}
		}
		for i := range m.Sources {
			s := &m.Sources[i]
			s.FormatPerso = formats[s.Source]
			s.Aide = aideSourceTW(q, *s)
		}
		for _, r := range reg.ReplisDe(m.ID) {
			etat := etats[m.Nom+"\x00"+r.Serveur+"\x00"+r.Adresse]
			m.Replis = append(m.Replis, repliTW{Serveur: r.Serveur, NomServeur: nomServeurTW(r.Serveur), Adresse: r.Adresse,
				Etat: etat, Texte: texteEtatRepliTW(q, etat)})
		}
		sort.Slice(m.Replis, func(i, j int) bool { return m.Replis[i].Adresse < m.Replis[j].Adresse })
	}
}

// postFormatTW : format personnalisé d'une source (vide : retiré).
func (c *Console) postFormatTW(q *req) {
	m, err := c.machineTWDuFormulaire(q)
	src := q.r.PostFormValue("source")
	format := webtrafic.ExtraireModele(q.r.PostFormValue("format"))
	if err == nil {
		err = config.ValiderSourceWeb(src)
	}
	if err == nil && format != "" {
		// Compilé ici aussi : l'erreur est montrée tout de suite, pas
		// seulement dans le journal de l'agent.
		if _, e := webtrafic.CompilerModele(format); e != nil {
			err = errors.New(q.Tf("format refusé : %v", e))
		}
	}
	if err == nil {
		err = c.ecrireReglagesTW(q, func(r *traficweb.Reglages) error {
			cle := strconv.FormatInt(m.ID, 10)
			if r.Formats == nil {
				r.Formats = map[string]map[string]string{}
			}
			f := map[string]string{}
			for k, v := range r.Formats[cle] {
				f[k] = v
			}
			if format == "" {
				delete(f, src)
			} else {
				f[src] = format
			}
			r.Formats[cle] = f
			return nil
		})
	}
	ok := q.Tf("%s : format enregistré (l'agent l'applique en quelques secondes)", m.Nom)
	if format == "" {
		ok = q.Tf("%s : format personnalisé retiré", m.Nom)
	}
	c.retour(q, retourTW(q), err, ok)
}

// postRepliTW : ajouter ou retirer une page de métriques.
func (c *Console) postRepliTW(q *req) {
	m, err := c.machineTWDuFormulaire(q)
	r := config.RepliWeb{Serveur: q.r.PostFormValue("serveur"), Adresse: strings.TrimSpace(q.r.PostFormValue("adresse"))}
	retirer := q.r.PostFormValue("retirer") == "1"
	if err == nil && !retirer {
		if !config.ServeursRepliWeb[r.Serveur] {
			err = errors.New(q.T("serveur inconnu"))
		} else if _, e := config.AdresseRepliWeb(r.Adresse); e != nil {
			err = errors.New(q.Tf("adresse refusée : %v", e))
		}
	}
	if err == nil {
		err = c.ecrireReglagesTW(q, func(reg *traficweb.Reglages) error {
			cle := strconv.FormatInt(m.ID, 10)
			if reg.Replis == nil {
				reg.Replis = map[string][]config.RepliWeb{}
			}
			l := slices.DeleteFunc(slices.Clone(reg.Replis[cle]), func(x config.RepliWeb) bool { return x.Adresse == r.Adresse })
			if !retirer {
				if len(l) >= config.MaxReplisWeb {
					return errors.New(q.Tf("%d pages au plus par machine", config.MaxReplisWeb))
				}
				l = append(l, r)
			}
			reg.Replis[cle] = l
			return nil
		})
	}
	ok := q.Tf("%s : page de métriques ajoutée", m.Nom)
	if retirer {
		ok = q.Tf("%s : page de métriques retirée", m.Nom)
	}
	c.retour(q, retourTW(q), err, ok)
}
