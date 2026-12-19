// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import "strings"

// Niveau des lignes Docker (SPEC § 247). Docker ne donne pas de niveau :
// seulement stdout / stderr, et beaucoup d'applications écrivent tout sur
// stderr. Sans niveau, une erreur d'un conteneur n'était ni colorée, ni
// comptée, ni prise par le filtre « Erreurs ». Le serveur devine donc le
// niveau d'après le début du message, à la réception (marche aussi avec
// les agents déjà installés).
//
// Règles prudentes, dans l'ordre :
//  1. une clé de niveau : level=error, "level":"warn", lvl=info,
//     "severity":"ERROR", loglevel… (logfmt, JSON ; niveaux numériques de
//     pino/bunyan : 30 info, 40 warn, 50 error, 60 fatal) ;
//  2. préfixe de klog (Kubernetes) : « E1219 10:00:00 » ;
//  3. un mot de niveau au début du message : en MAJUSCULES (ERROR, WARN,
//     [INFO]…), entre crochets ([error], [warn] de nginx) ou en tête suivi
//     de « : » (« Error: », « panic: »).
//
// Un simple « error » au milieu d'une phrase ne suffit pas (« 0 errors »,
// « error_page ») : on préfère ne rien deviner que se tromper.
//
// Coût : lecture des 300 premiers octets au plus, une copie en minuscules
// de ces octets ; environ 1 µs par ligne (banc BenchmarkNiveauDocker).

// debutLu : octets du message examinés (les niveaux sont au début).
const (
	debutLu = 300
	motsLus = 120 // règle 3 : le mot de niveau doit être tout près du début
)

// niveauDocker : niveau deviné (noms syslog : err, warning, info…), ou ""
// si le message ne dit rien de sûr.
func niveauDocker(msg string) string {
	s := msg
	if len(s) > debutLu {
		s = s[:debutLu]
	}
	if n := niveauCle(s); n != "" {
		return n
	}
	if n := niveauKlog(s); n != "" {
		return n
	}
	return niveauMot(s)
}

// clesNiveau : noms de clé reconnus (en minuscules).
var clesNiveau = []string{"level", "lvl", "severity", "loglevel"}

// niveauCle : règle 1 (clé = valeur, ou "clé": "valeur").
func niveauCle(s string) string {
	// Pas de copie si aucune clé n'est possible (cas le plus courant :
	// messages en texte libre).
	if !strings.ContainsAny(s, "=:") {
		return ""
	}
	bas := strings.ToLower(s)
	for _, cle := range clesNiveau {
		for depart := 0; ; {
			i := strings.Index(bas[depart:], cle)
			if i < 0 {
				break
			}
			i += depart
			depart = i + len(cle)
			// La clé est un mot entier : « level » mais pas « loglevel »
			// (cherché à part) ni « levels ». « log.level » (ECS) est accepté.
			if i > 0 && estLettreChiffre(bas[i-1]) {
				continue
			}
			if v, ok := valeurApres(bas[depart:]); ok {
				if n := normaliserNiveau(v, cle == "level"); n != "" {
					return n
				}
			}
		}
	}
	return ""
}

// valeurApres : la valeur qui suit une clé : [" ] [espaces] = ou : [espaces] ["] valeur.
func valeurApres(s string) (string, bool) {
	i := 0
	if i < len(s) && s[i] == '"' {
		i++
	}
	for i < len(s) && s[i] == ' ' {
		i++
	}
	if i >= len(s) || (s[i] != '=' && s[i] != ':') {
		return "", false
	}
	i++
	for i < len(s) && s[i] == ' ' {
		i++
	}
	if i < len(s) && (s[i] == '"' || s[i] == '\'') {
		i++
	}
	j := i
	for j < len(s) && estLettreChiffre(s[j]) {
		j++
	}
	if j == i {
		return "", false
	}
	return s[i:j], true
}

// niveauKlog : règle 2, « E1219 10:00:00.123456 … » (lettre, mois+jour, espace).
func niveauKlog(s string) string {
	if len(s) < 9 || s[5] != ' ' || s[8] != ':' {
		return ""
	}
	for _, c := range []byte(s[1:5]) {
		if c < '0' || c > '9' {
			return ""
		}
	}
	switch s[0] {
	case 'E':
		return "err"
	case 'W':
		return "warning"
	case 'F':
		return "crit"
	case 'I':
		return "info"
	}
	return ""
}

// niveauMot : règle 3, le premier mot de niveau près du début.
func niveauMot(s string) string {
	if len(s) > motsLus {
		s = s[:motsLus]
	}
	for i := 0; i < len(s); {
		if !estLettre(s[i]) {
			i++
			continue
		}
		j := i
		for j < len(s) && estLettre(s[j]) {
			j++
		}
		mot, debut := s[i:j], i
		avant, apres := byte(' '), byte(' ')
		if i > 0 {
			avant = s[i-1]
		}
		if j < len(s) {
			apres = s[j]
		}
		i = j
		if estChiffre(apres) {
			continue // « ERROR404 », identifiant
		}
		bas := strings.ToLower(mot)
		switch {
		case avant == '[' && apres == ']', avant == '<' && apres == '>':
			// [error], [WARN], <warning> : toute casse.
			if n := normaliserNiveau(bas, false); n != "" {
				return n
			}
		case estMajuscules(mot) && bordAvant(avant) && bordApres(apres):
			// ERROR, WARN:, |INFO|, ERR (zerolog) : en majuscules seulement
			// (le mot « error » en minuscules est trop souvent du texte).
			if n := normaliserNiveau(bas, false); n != "" {
				return n
			}
		case debut == 0 && apres == ':':
			// En tête : « Error: … » (Node), « panic: … » (Go), « Warning: … ».
			switch bas {
			case "error", "fatal", "panic", "warning", "warn":
				return normaliserNiveau(bas, false)
			}
		}
	}
	return ""
}

// normaliserNiveau : nom syslog d'un niveau écrit librement (en minuscules).
// numerique : accepter les niveaux de pino/bunyan (clé « level » seulement).
func normaliserNiveau(v string, numerique bool) string {
	switch v {
	case "error", "err", "eror", "errors":
		return "err"
	case "warn", "warning", "wrn", "warnings":
		return "warning"
	case "fatal", "panic", "crit", "critical", "crt", "dpanic":
		return "crit"
	case "alert":
		return "alert"
	case "emerg", "emergency":
		return "emerg"
	case "notice":
		return "notice"
	case "info", "inf", "information", "informational":
		return "info"
	case "debug", "dbg", "dbug", "trace", "trc", "verbose":
		return "debug"
	}
	if numerique {
		switch v {
		case "10", "20":
			return "debug"
		case "30":
			return "info"
		case "40":
			return "warning"
		case "50":
			return "err"
		case "60":
			return "crit"
		}
	}
	return ""
}

func estLettre(c byte) bool  { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func estChiffre(c byte) bool { return c >= '0' && c <= '9' }

func estLettreChiffre(c byte) bool { return estLettre(c) || estChiffre(c) || c == '_' }

func estMajuscules(m string) bool {
	for _, c := range []byte(m) {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return len(m) >= 3
}

// bordAvant / bordApres : un mot isolé (pas « /INFO » ni « INFO.txt »).
func bordAvant(c byte) bool {
	return c == ' ' || c == '[' || c == '(' || c == '|' || c == '\t'
}

func bordApres(c byte) bool {
	return c == ' ' || c == ']' || c == ')' || c == ':' || c == '|' || c == ',' || c == '\t'
}
