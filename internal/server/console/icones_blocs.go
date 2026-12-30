// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"html/template"
	"strings"
)

// Icône devant le titre de chaque bloc (SPEC § 507). Dans un gabarit :
// <h2>{{ic "disque"}}{{t "Tous les disques"}}</h2> ; les icônes sont dans le
// morceau « icones ». TestIconesDesBlocs refuse un titre sans icône.

// iconeBloc : sur un petit carré teinté ; orange pour ce qui est à faire.
func iconeBloc(nom string) template.HTML {
	classe := "ic-bloc"
	if nom == "attention" {
		classe += " a-faire"
	}
	return template.HTML(`<span class="` + classe + `" aria-hidden="true"><svg class="icone"><use href="#i-` + template.HTMLEscapeString(nom) + `"></use></svg></span>`) // #nosec G203 -- échappé
}

// iconesTitres : blocs dont le titre vient du serveur.
var iconesTitres = map[string]string{
	// Nouvelle règle : types proposés
	"CPU élevé": "cpu", "Mémoire presque pleine": "memoire", "Disque presque plein": "disque", "Service systemd en échec": "reglages",
	"Conteneur arrêté": "conteneur", "Certificat bientôt expiré": "cle", "Machine muette": "machines",
	// CrowdSec
	"Scénarios": "bouclier", "Cibles": "cible", "Pays": "globe", "Hébergeurs": "nuage", "Vues par": "machines",
	// Comparer deux machines
	"Système et matériel": "carte-mere", "Usage sur 7 jours": "graphique", "Réglages de l'agent qui diffèrent": "reglages",
	// Fonctions
	"Pages et données": "tableaux", "Vers l'extérieur": "globe",
	// Échéances
	"Dépassées": "attention", "Dans les 30 jours": "horloge",
}

func iconeTitre(titre, sinon string) template.HTML {
	return iconeBloc(cmp.Or(iconesTitres[titre], sinon))
}

// motsPanneaux : icône d'une courbe ou d'un tableau d'un tableau de bord, d'après
// les mots de son titre, en français et en anglais ; le premier trouvé gagne.
// L'icône choisie dans l'éditeur passe avant.
var motsPanneaux = []struct{ mots, icone string }{
	{"température temperature thermique thermal capteur sensor", "temperature"}, {"ventilateur fans", "ventilateur"},
	{"sauvegarde backup", "sauvegarde"}, {"batterie battery autonomie runtime", "batterie"},
	{"tension voltage onduleur ups puissance power", "eclair"}, {"certificat échéance expir", "cle"},
	{"pare-feu firewall états state", "mur"}, {"dns sites web http", "web"},
	{"mémoire memory swap cache", "memoire"}, {"disque disk fichiers file volume stockage storage espace space smart secteurs sectors zfs", "disque"},
	{"trafic traffic réseau network interface paquets packet latence latency ping perte drops", "reseau"},
	{"processeur processor cpu charge load pression pressure", "cpu"}, {"conteneur container docker", "conteneur"},
	{"requêtes queries requests connexions connections logins copie replica taille size base transactions commandes commands", "base"},
	{"redémarr restart", "horloge"}, {"service unité unit processus process", "couches"},
	{"machine nœud node invité guest collecte nas", "machines"},
}

func iconePanneau(titre, genre string) template.HTML {
	// Début de mot seulement : « ups » n'est pas dans « lookups ».
	titre = " " + strings.NewReplacer("'", " ", "’", " ", "(", " ").Replace(strings.ToLower(titre))
	for _, x := range motsPanneaux {
		for m := range strings.FieldsSeq(x.mots) {
			if strings.Contains(titre, " "+m) {
				return iconeBloc(x.icone)
			}
		}
	}
	if genre == "tableau" {
		return iconeBloc("tableaux")
	}
	return iconeBloc("graphique")
}
