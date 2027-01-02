// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"cmp"
	"strings"
)

// Icône devant le titre de chaque page (SPEC § 622), posée ici, à l'envoi de la
// page : rien à écrire dans les gabarits, et une nouvelle page a la sienne d'office
// (celle de son entrée du menu).

// iconesPages : pages qui ont mieux que l'icône de leur entrée du menu
// (les pages de Réglages, les onglets de Machines et d'Alertes…).
var iconesPages = map[string]string{
	// Alertes
	"sourdine": "horloge", "envois": "envoi", "envoi-page": "envoi", "incidents": "eclair", "incident": "eclair",
	"coupures": "maison", "disponibilite": "jauge", "evenements": "activite", "rapport-parc": "calendrier",
	// Machines
	"agents": "cpu", "maj": "telechargement", "maj-systeme": "telechargement", "inventaire": "carte-mere",
	"elements": "etiquette", "echeances": "calendrier", "taille-vm": "stockage", "disques": "disque",
	"modeles": "etoile", "modele-machine": "etoile", "modele-perso": "etoile", "reprise": "dossier", "impact": "lien",
	"place-docker": "corbeille", "internet": "routeur",
	// Réglages
	"notifications": "alertes", "modeles_notif": "crayon", "olvid": "telephone", "olvid-installer": "telephone",
	"domotique": "maison", "statut-reglages": "activite", "conservation": "stockage", "sauvegardes": "sauvegarde",
	"export": "dossier", "import": "dossier", "maj-serveur": "telechargement", "certificats": "cle", "interface": "ecran",
	"utilisateurs": "utilisateurs", "securite": "securite", "oidc": "cadenas", "audit": "audit", "fonctions": "eclair",
	"sites": "etiquette", "ipam-reglages": "reseau", "reglages-trafic-web": "web",
	// Ailleurs
	"accueil": "ensemble", "compte": "utilisateur", "assistant": "ampoule", "introuvable": "loupe", "refusee": "cadenas",
	"blocage-jeton": "bouclier", "regles-import": "dossier", "regles-importer": "dossier",
}

// iconePage : icône du titre de la page ; "" : aucune (connexion…).
func iconePage(nom string, p Page) string {
	menu := ""
	for _, e := range entreesMenu {
		if e.Cle == p.menuDe() {
			menu = e.Icone
		}
	}
	return cmp.Or(iconesPages[strings.TrimSuffix(nom, "-fragment")], menu)
}

// poserIconePage : l'icône juste après l'ouverture du premier <h1>.
func poserIconePage(page []byte, icone string) []byte {
	if icone == "" {
		return page
	}
	i := bytes.Index(page, []byte("<h1"))
	if i < 0 {
		return page
	}
	// Le titre a déjà son icône juste devant (celle choisie pour un tableau de bord).
	if bytes.HasSuffix(bytes.TrimSpace(page[:i]), []byte("</svg></span>")) {
		return page
	}
	// Fin de la balise : un « > » écrit dans un title="…" est déjà échappé (&gt;).
	j := bytes.IndexByte(page[i:], '>')
	if j < 0 {
		return page
	}
	j += i + 1
	svg := `<span class="ic-page" aria-hidden="true"><svg class="icone"><use href="#i-` + icone + `"></use></svg></span>`
	out := make([]byte, 0, len(page)+len(svg))
	return append(append(append(out, page[:j]...), svg...), page[j:]...)
}
