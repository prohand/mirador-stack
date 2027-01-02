// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Seuils des règles fournies par Mirador (SPEC § 591) : « Régler », sur une
// alerte, change le nombre dans la règle sans montrer son PromQL. Le seuil
// vaut pour toutes les machines. Une règle réécrite par l'utilisateur n'est
// plus reconnue : « Régler » ouvre alors la règle, comme avant.

// seuilFourni : où est le nombre dans l'expression, et comment le montrer.
type seuilFourni struct {
	// Morceau de l'expression d'origine ; le nombre est entre accolades.
	// Présent plusieurs fois (même seuil pour deux bases) : tous changent.
	morceau string
	titre   string
	unite   string
	// facteur : valeur montrée = nombre de l'expression × facteur.
	facteur  float64
	min, max float64
}

var seuilsFournis = map[string]seuilFourni{
	"InstantaneAncien":               {"> {7} * 86400", "Âge d'un instantané", "jours", 1, 1, 365},
	"ProxmoxInviteCpuSature":         {"> {0.95}", "Processeur utilisé", "%", 100, 1, 99},
	"ProxmoxConteneurMemoireSaturee": {"> {0.95}", "Mémoire utilisée", "%", 100, 1, 99},
	"DhcpPlagePresquePleine":         {"> {0.9} < 1", "Adresses prises", "%", 100, 1, 99},
	"SauvegardePBSAncienne":          {"> {36} * 3600 and", "Âge de la dernière sauvegarde", "h", 1, 1, 191}, // à 8 jours, une autre règle prend la suite
	"DepotSauvegardePlein":           {"< {0.1} and", "Place libre", "%", 100, 1, 90},
	"SauvegardeTropAncienne":         {"> {26} * 3600", "Âge de la dernière sauvegarde", "h", 1, 1, 720},
	"HorlogeDecalee":                 {"> {60}", "Décalage de l'horloge", "s", 1, 1, 600}, // à 10 min, les mesures sont refusées
	"AgentPlanteEnBoucle":            {">= {3}", "Arrêts en une heure", "", 1, 1, 12},
	"DomaineExpireBientot":           {"86400 < {30}", "Temps restant", "jours", 1, 1, 365},
	"DomaineExpireTresBientot":       {"86400 < {7}", "Temps restant", "jours", 1, 1, 90},
	"SshReussiApresEchecs":           {">= {10}", "Essais ratés", "", 1, 1, 10000},
	"MailEnvoiInhabituel":            {"> {100}", "Destinataires en une heure", "", 1, 1, 1e6},
	"CrowdsecPic":                    {"> {30} and", "Alertes en une heure", "", 1, 1, 1e6},
	"MailFileAttente":                {"> {20}", "Mails en attente", "", 1, 0, 1e6},
	"MailBoitePleine":                {">= {0.95}", "Place utilisée", "%", 100, 1, 100},
	"BaseConnexionsPresquePleines":   {">= {0.85}", "Connexions prises", "%", 100, 1, 100},
	"BaseCopieEnRetard":              {"> {300}", "Retard", "min", 1. / 60, 0.5, 10080},
	"CopieMongoEnRetard":             {"> {300}", "Retard", "min", 1. / 60, 0.5, 10080},
	"BaseTransactionOubliee":         {"> {1800}", "Durée", "min", 1. / 60, 1, 10080},
	"BaseGrossitVite":                {"> {2e9} and", "Place prise en un jour", "Go", 1e-9, 0.1, 10000},
	"FichierBaseGrossitVite":         {"> {2e9} and", "Place prise en un jour", "Go", 1e-9, 0.1, 10000},
	"JournalBaseGonfle":              {"> {1e9} and", "Taille du journal", "Go", 1e-9, 0.1, 10000},
	"RedisPresquePlein":              {"> {0.9} and", "Mémoire utilisée", "%", 100, 1, 99},
	"AttaquesWeb":                    {">= {50}", "Requêtes en une heure", "", 1, 1, 1e6},
	"WindowsConnexionsRatees":        {">= {20}", "Essais ratés", "", 1, 1, 1e6},
	"BlocageInefficace":              {">= {20}", "Essais en une heure", "", 1, 1, 1e6},
	"ServeurDisquePresquePlein":      {"< {0.10}", "Place libre", "%", 100, 1, 90},
	"EvaluationAlertesLente":         {"> {10}", "Durée", "s", 1, 1, 60},
	"DisqueLent":                     {"> {0.2} and", "Durée", "ms", 1000, 1, 60000},
	"ProcesseurPrisParHebergeur":     {"> {10}", "Processeur pris", "%", 1, 6, 99}, // la fin attend 5 points de moins
	"ConntrackPresquePlein":          {"> {0.8}", "Table remplie", "%", 100, 1, 99},
	"DescripteursPresqueEpuises":     {"> {0.8}", "Fichiers ouverts", "%", 100, 1, 99},
	"ConteneurTresBavard":            {"> {50e6}", "Débit", "Mbit/s", 1e-6, 1, 100000},
	"TraficWebErreurs":               {"* 100 > {5} and", "Réponses 5xx", "%", 1, 0.1, 99},
	"TraficWebLent":                  {"> {0.8} and", "Durée", "ms", 1000, 1, 60000},
	"TraficWebScan":                  {"> {200}", "Réponses 4xx en 5 min", "", 1, 1, 1e6},
}

// formeSeuil : l'expression fournie, prête à être reconnue et réécrite.
type formeSeuil struct {
	seuilFourni
	origine string         // expression fournie, telle quelle
	re      *regexp.Regexp // la même, un groupe par nombre
	trous   []string       // la même, coupée aux nombres
	defaut  float64
}

const nombreSeuil = `([0-9.]+(?:[eE][+-]?[0-9]+)?)`

var formesSeuils = sync.OnceValue(func() map[string]formeSeuil {
	out := map[string]formeSeuil{}
	for _, r := range ReglesMirador() {
		s, ok := seuilsFournis[r.Nom]
		if !ok {
			continue
		}
		avant, reste, _ := strings.Cut(s.morceau, "{")
		nombre, apres, _ := strings.Cut(reste, "}")
		// Le nombre finit là : « > 20 » ne reconnaît pas le début de « > 200 ».
		coupe := regexp.MustCompile(regexp.QuoteMeta(avant) + regexp.QuoteMeta(nombre) + `(?:` + regexp.QuoteMeta(apres) + `)(?:$|[ )])`)
		expr := normaliserExpr(r.Expr)
		f := formeSeuil{seuilFourni: s, origine: r.Expr}
		debut := 0
		for _, i := range coupe.FindAllStringIndex(expr, -1) {
			n := i[0] + len(avant)
			f.trous = append(f.trous, expr[debut:n])
			debut = n + len(nombre)
		}
		if f.trous == nil {
			continue // impossible : TestSeuilsFournis le vérifie
		}
		f.trous = append(f.trous, expr[debut:])
		motif := make([]string, len(f.trous))
		for i, t := range f.trous {
			motif[i] = regexp.QuoteMeta(t)
		}
		f.re = regexp.MustCompile("^" + strings.Join(motif, nombreSeuil) + "$")
		x, _ := strconv.ParseFloat(nombre, 64)
		f.defaut = arrondi(x * s.facteur)
		out[r.Nom] = f
	}
	return out
})

// arrondi : 12 chiffres, pour effacer les restes de calcul (0,1 × 3).
func arrondi(v float64) float64 {
	x, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 12, 64), 64)
	return x
}

// SeuilRegle : le seuil d'une règle fournie, comme il est montré.
type SeuilRegle struct {
	Titre, Unite             string
	Valeur, Defaut, Min, Max float64
	Dessous                  bool // l'alerte part en dessous du seuil (place libre, jours restants)
}

// SeuilDeRegle lit le seuil d'une règle fournie. Faux : règle sans seuil
// simple, à l'utilisateur, ou dont l'expression a été réécrite.
func SeuilDeRegle(r Regle) (SeuilRegle, bool) {
	f, ok := formesSeuils()[r.Nom]
	if !ok || r.Origine != "mirador" {
		return SeuilRegle{}, false
	}
	m := f.re.FindStringSubmatch(normaliserExpr(r.Expr))
	if m == nil {
		return SeuilRegle{}, false
	}
	for _, x := range m[2:] {
		if x != m[1] {
			return SeuilRegle{}, false // deux seuils différents : choix de l'utilisateur
		}
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return SeuilRegle{}, false
	}
	return SeuilRegle{f.titre, f.unite, arrondi(v * f.facteur), f.defaut, f.min, f.max, strings.Contains(f.morceau, "< {")}, true
}

// AvecSeuil : la même règle avec un autre seuil, dans l'unité montrée. La
// valeur d'origine redonne exactement la règle fournie.
func AvecSeuil(r Regle, v float64) (Regle, error) {
	s, ok := SeuilDeRegle(r)
	if !ok {
		return r, fmt.Errorf("la règle %s n'a pas de seuil à régler ici", r.Nom)
	}
	if math.IsNaN(v) || v < s.Min || v > s.Max {
		return r, fmt.Errorf("%s : entre %g et %g", s.Titre, s.Min, s.Max)
	}
	f := formesSeuils()[r.Nom]
	if v == s.Defaut {
		r.Expr = f.origine
		return r, nil
	}
	r.Expr = strings.Join(f.trous, strconv.FormatFloat(arrondi(v/f.facteur), 'f', -1, 64))
	return r, nil
}

// textesAvecSeuil : textes d'avant qui citaient le seuil (« moins de 10 %
// libre ») ; faux dès qu'il change, ils ne le citent plus. Remplacés au
// démarrage si l'utilisateur ne les a pas réécrits.
var textesAvecSeuil = map[string]struct{ resume, description string }{
	"BaseGrossitVite": {
		description: "Plus de la moitié de sa taille d'hier, et plus de 2 Go. Causes courantes : import, journal d'une application jamais vidé, nettoyage (VACUUM) bloqué par une transaction oubliée. Que faire : chercher la table qui grossit avant que le disque soit plein. Import voulu : rien à faire, l'alerte se ferme le lendemain.",
	},
	"ConteneurTresBavard": {
		description: "Reçu + envoyé par le conteneur, au-dessus de 50 Mbit/s pendant 30 min. Normal pour une sauvegarde ou un téléchargement ; sinon, voir la page Bande passante et les logs du conteneur.",
	},
	"DepotSauvegardePlein": {
		resume: "Dépôt {{ $labels.depot }} de {{ $labels.instance }} presque plein (moins de 10 % libres)",
	},
	"DisqueLent": {
		description: "Temps moyen d'une lecture ou écriture (/proc/diskstats) au-dessus de 200 ms pendant 15 min. Souvent un disque qui fatigue (voir SMART), un NAS ou un stockage réseau saturé, ou une sauvegarde lourde. Que faire : regarder la page de la machine (onglet Disques) et smartctl -a.",
	},
	"DomaineExpireBientot": {
		resume: resumeDomaineExpire0201, // pas le seuil : « 333.3m jours » (revue du 02/01)
	},
	"DomaineExpireTresBientot": {
		resume: resumeDomaineExpire0201,
	},
	"FichierBaseGrossitVite": {
		description: "Base SQLite ou DuckDB : plus de la moitié de sa taille d'hier, et plus de 2 Go. Causes courantes : import, historique jamais nettoyé. Que faire : régler la durée de conservation dans l'application avant que le disque soit plein. Import voulu : rien à faire, l'alerte se ferme le lendemain.",
	},
	"InstantaneAncien": {
		description: "Un instantané (ESXi) ou point de contrôle (Hyper-V) n'est pas une sauvegarde : tant qu'il existe, chaque écriture de la VM va dans un fichier à part qui grossit sans fin et la ralentit ; il peut remplir la banque de données. Que faire : le supprimer (ou le fusionner) une fois le changement validé ; un point de contrôle de « récupération » laissé par un logiciel de sauvegarde se supprime aussi. Seuil : 7 jours.",
	},
	"MailBoitePleine": {
		description: "Plus de 95 % de sa limite : bientôt, ses mails seront refusés. Faire de la place ou augmenter la limite sur le serveur de messagerie.",
	},
	"SauvegardePBSAncienne": {
		resume:      "Pas de sauvegarde de {{ $labels.groupe }} depuis plus de 36 h sur {{ $labels.instance }} (datastore {{ $labels.datastore }})",
		description: "Dernier instantané complet du groupe dans le datastore Proxmox Backup Server, lu par l'agent du PBS. Sauvegarde hebdomadaire : allonger le seuil dans la règle (ou la désactiver).",
	},
	"SauvegardeTropAncienne": {
		description: "Aucune sauvegarde réussie depuis plus de 26 h (planifiée chaque nuit). Voir la commande « sauvegardes » du serveur.",
	},
	"ServeurDisquePresquePlein": {
		resume: "Disque des données de mirador-server : moins de 10 % libre",
	},
	"TraficWebErreurs": {
		description: "Plus de 5 % de réponses 5xx pendant 5 min (au moins 1 requête par seconde). Voir les requêtes en erreur (bouton en haut de l'alerte, page Trafic web › Requêtes HTTP) et les logs de l'application derrière le proxy.",
	},
	"TraficWebLent": {
		description: "95 % des requêtes répondent en moins de cette durée ; seuil : 800 ms pendant 10 min (au moins 10 requêtes par minute). Seulement si le journal d'accès donne la durée.",
	},
}

// corrigerTexteSeuil remet les textes d'aujourd'hui ; vrai si la règle a changé.
func corrigerTexteSeuil(r *Regle, fournies map[string]Regle) bool {
	avant, ok := textesAvecSeuil[r.Nom]
	if _, connue := SeuilDeRegle(*r); !ok || !connue {
		return false
	}
	change, f := false, fournies[r.Nom]
	if avant.resume != "" && r.Resume == avant.resume {
		r.Resume, change = f.Resume, true
	}
	if avant.description != "" && r.Description == avant.description {
		r.Description, change = f.Description, true
	}
	return change
}
