// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"errors"
	"strconv"
	"strings"
)

// Formats personnalisés (SPEC § 219, lot 4) : l'administrateur recopie dans
// l'interface la ligne de format de son serveur, avec la syntaxe de nginx
// (« log_format » : $remote_addr, $status…) ou d'Apache (« LogFormat » :
// %h, %>s…). L'agent en fait une suite de textes fixes et de champs, puis
// lit chaque ligne en avançant d'un texte fixe au suivant : pas
// d'expression régulière, un seul passage sur la ligne.
//
// Le modèle ne sert qu'à découper : rien n'est lancé, aucun fichier n'est
// ouvert d'après lui.

// FormatPerso : nom du format d'une source lue avec un modèle.
const FormatPerso = "perso"

// Bornes d'un modèle.
const (
	LongueurModeleMax = 1000
	maxChampsModele   = 40
)

// Champs reconnus (les autres sont lus puis ignorés).
const (
	champIgnore = iota
	champIP
	champHote
	champRequete // « GET /chemin HTTP/1.1 »
	champMethode
	champChemin
	champCode
	champEnvoye
	champRecu
	champDureeS     // secondes (nginx $request_time, Apache %T)
	champDureeMS    // millisecondes (Apache %{ms}T)
	champDureeUS    // microsecondes (Apache %D, %{us}T)
	champDureeAmont // nginx $upstream_response_time : pris si $request_time manque
	champLogiciel
	champEnteteAmont // nginx $upstream_header_time (SPEC § 599)
	champCodeAmont   // nginx $upstream_status
	champIPProxy     // adresse du proxy devant le serveur : prise si celle du visiteur manque
)

// variablesNginx : variables de log_format utiles.
var variablesNginx = map[string]int{
	"remote_addr": champIP, "binary_remote_addr": champIgnore, "http_x_forwarded_for": champIgnore, "realip_remote_addr": champIPProxy,
	"host": champHote, "http_host": champHote, "server_name": champHote,
	"request": champRequete, "request_method": champMethode, "request_uri": champChemin, "uri": champChemin, "document_uri": champChemin,
	"status": champCode, "body_bytes_sent": champEnvoye, "bytes_sent": champEnvoye, "request_length": champRecu,
	"request_time": champDureeS, "upstream_response_time": champDureeAmont, "http_user_agent": champLogiciel,
	"upstream_header_time": champEnteteAmont, "upstream_status": champCodeAmont,
}

// morceau : texte fixe (champ < 0) ou champ.
type morceau struct {
	texte string
	champ int // -1 : texte fixe
}

// Modele : un format personnalisé prêt à lire des lignes.
type Modele struct {
	morceaux []morceau
	avecCode bool // le code de réponse est lu (obligatoire)
}

// ExtraireModele : la ligne de configuration entière est acceptée
// (« log_format nom '…' '…'; access_log …; » de nginx, « LogFormat "…" nom »
// d'Apache) : seul le format entre guillemets est gardé. Autre texte :
// inchangé (SPEC § 446).
func ExtraireModele(s string) string {
	s = strings.TrimSpace(s)
	mot, reste, _ := strings.Cut(s, " ")
	nginx := mot == "log_format"
	if !nginx && !strings.EqualFold(mot, "LogFormat") {
		return s
	}
	var out strings.Builder
	trouve := false
	for i := 0; i < len(reste); i++ {
		c := reste[i]
		if nginx && c == ';' {
			break
		}
		if c != '\'' && c != '"' {
			continue
		}
		// Texte jusqu'au même guillemet ; « \" » en fait partie.
		j := i + 1
		for j < len(reste) && reste[j] != c {
			if reste[j] == '\\' && j+1 < len(reste) {
				j++
			}
			j++
		}
		if j >= len(reste) {
			return s // guillemet jamais fermé : refusé ou lu tel quel
		}
		out.WriteString(reste[i+1 : j])
		trouve = true
		if !nginx {
			break // Apache : un seul texte, puis son nom
		}
		i = j
	}
	if !trouve {
		return s
	}
	return out.String()
}

// CompilerModele : modèle nginx ou Apache → suite de morceaux. Refusé : vide,
// trop long, sur plusieurs lignes, sans le code de réponse, deux champs
// sans texte fixe entre eux (on ne saurait pas où couper).
func CompilerModele(s string) (*Modele, error) {
	s = ExtraireModele(s)
	switch {
	case s == "":
		return nil, errors.New("modèle vide")
	case len(s) > LongueurModeleMax:
		return nil, errors.New("modèle trop long (1 000 caractères au plus)")
	case strings.ContainsAny(s, "\r\n\x00"):
		return nil, errors.New("modèle sur une seule ligne")
	}
	// Recopié depuis un fichier de configuration : guillemets ou apostrophes
	// autour, « \" » d'Apache.
	if len(s) >= 2 && (s[0] == '\'' && s[len(s)-1] == '\'' || s[0] == '"' && s[len(s)-1] == '"') {
		s = s[1 : len(s)-1]
	}
	s = strings.ReplaceAll(s, `\"`, `"`)
	var m Modele
	var fixe strings.Builder
	ajouterChamp := func(c int) error {
		if fixe.Len() > 0 {
			m.morceaux = append(m.morceaux, morceau{texte: fixe.String(), champ: -1})
			fixe.Reset()
		} else if n := len(m.morceaux); n > 0 && m.morceaux[n-1].champ >= 0 {
			return errors.New("deux champs se suivent sans texte entre eux : impossible de savoir où couper")
		}
		if len(m.morceaux) >= 2*maxChampsModele {
			return errors.New("trop de champs (40 au plus)")
		}
		m.morceaux = append(m.morceaux, morceau{champ: c})
		if c == champCode {
			m.avecCode = true
		}
		return nil
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '$': // nginx : $nom ou ${nom}
			j := i + 1
			var nom string
			if j < len(s) && s[j] == '{' {
				k := strings.IndexByte(s[j:], '}')
				if k < 0 {
					return nil, errors.New("« ${ » sans « } »")
				}
				nom, j = s[j+1:j+k], j+k+1
			} else {
				for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9' || s[j] == '_') {
					j++
				}
				nom = s[i+1 : j]
			}
			if nom == "" {
				fixe.WriteByte('$')
				i++
				continue
			}
			if err := ajouterChamp(variablesNginx[strings.ToLower(nom)]); err != nil {
				return nil, err
			}
			i = j
		case '%': // Apache : %h, %>s, %{Nom}i, %{ms}T, %%
			champ, n, err := directiveApache(s[i:])
			if err != nil {
				return nil, err
			}
			if n == 2 && s[i+1] == '%' {
				fixe.WriteByte('%')
				i += 2
				continue
			}
			if champ == champTemps {
				// %t écrit « [10/Oct/2000:13:55:36 -0700] » : crochets compris.
				fixe.WriteByte('[')
				if err := ajouterChamp(champIgnore); err != nil {
					return nil, err
				}
				fixe.WriteByte(']')
			} else if err := ajouterChamp(champ); err != nil {
				return nil, err
			}
			i += n
		default:
			fixe.WriteByte(c)
			i++
		}
	}
	if fixe.Len() > 0 {
		m.morceaux = append(m.morceaux, morceau{texte: fixe.String(), champ: -1})
	}
	if !m.avecCode {
		return nil, errors.New("le code de réponse manque ($status ou %>s)")
	}
	return &m, nil
}

// champTemps : %t d'Apache (entre crochets, avec une espace dedans).
const champTemps = 100

// directiveApache : champ d'une directive « % » et sa longueur.
func directiveApache(s string) (int, int, error) {
	i := 1
	for i < len(s) && (s[i] == '>' || s[i] == '<' || s[i] == '!' || s[i] == ',' || s[i] >= '0' && s[i] <= '9') {
		i++ // modificateurs : %>s, %!200,304u…
	}
	arg := ""
	if i < len(s) && s[i] == '{' {
		k := strings.IndexByte(s[i:], '}')
		if k < 0 {
			return 0, 0, errors.New("« %{ » sans « } »")
		}
		arg, i = s[i+1:i+k], i+k+1
	}
	if i >= len(s) {
		return 0, 0, errors.New("« % » sans lettre à la fin")
	}
	n := i + 1
	switch s[i] {
	case '%':
		return champIgnore, n, nil
	case 'h', 'a':
		if s[i] == 'a' && arg == "c" { // %{c}a : qui s'est connecté (mod_remoteip)
			return champIPProxy, n, nil
		}
		return champIP, n, nil
	case 'v', 'V':
		return champHote, n, nil
	case 'r':
		return champRequete, n, nil
	case 'm':
		return champMethode, n, nil
	case 'U':
		return champChemin, n, nil
	case 's':
		return champCode, n, nil
	case 'b', 'B', 'O':
		return champEnvoye, n, nil
	case 'I':
		return champRecu, n, nil
	case 'D':
		return champDureeUS, n, nil
	case 'T':
		switch strings.ToLower(arg) {
		case "ms":
			return champDureeMS, n, nil
		case "us":
			return champDureeUS, n, nil
		}
		return champDureeS, n, nil
	case 't':
		if arg != "" {
			return champIgnore, n, nil // format d'heure choisi : sans crochets
		}
		return champTemps, n, nil
	case 'i':
		switch strings.ToLower(arg) {
		case "user-agent":
			return champLogiciel, n, nil
		case "host":
			return champHote, n, nil
		}
		return champIgnore, n, nil
	}
	return champIgnore, n, nil
}

// finListeAmont : fin d'un champ $upstream_… de nginx. Plusieurs serveurs
// essayés : « 502, 200 » ou « 502 : 200 ». Dans un format sans guillemets, le
// texte qui suit le champ (une espace) est aussi dans la liste.
func finListeAmont(ligne string, pos, fin int, suite string) int {
	for fin > pos {
		saut := 0
		switch {
		case ligne[fin-1] == ',' && strings.HasPrefix(ligne[fin:], " "):
			saut = 1
		case strings.HasPrefix(ligne[fin:], " : "):
			saut = 3
		default:
			return fin
		}
		k := strings.Index(ligne[fin+saut:], suite)
		if k < 0 {
			return fin
		}
		fin += saut + k
	}
	return fin
}

// Lire : une ligne selon le modèle. Chaque champ va jusqu'au texte fixe
// qui le suit (le dernier, jusqu'à la fin de la ligne).
func (m *Modele) Lire(ligne string) (Requete, bool) {
	r := Requete{Envoye: -1, Recu: -1, Duree: -1}
	pos := 0
	dureeAmont := -1.0 // $upstream_response_time, pris si rien d'autre
	var derriere amont
	proxy := ""
	for i, x := range m.morceaux {
		if x.champ < 0 {
			if !strings.HasPrefix(ligne[pos:], x.texte) {
				return r, false
			}
			pos += len(x.texte)
			continue
		}
		fin := len(ligne)
		if i+1 < len(m.morceaux) {
			k := strings.Index(ligne[pos:], m.morceaux[i+1].texte)
			if k < 0 {
				return r, false
			}
			fin = pos + k
			if x.champ == champDureeAmont || x.champ == champEnteteAmont || x.champ == champCodeAmont {
				fin = finListeAmont(ligne, pos, fin, m.morceaux[i+1].texte)
			}
		}
		v := ligne[pos:fin]
		pos = fin
		switch x.champ {
		case champIP:
			if !estAdresse(r.IP) { // la première adresse ; « %h » peut être un nom
				r.IP = v
			}
		case champIPProxy:
			proxy = v
		case champHote:
			if r.Hote == "" {
				r.Hote = normaliserHote(v)
			}
		case champRequete:
			r.lireLigneRequete(v)
		case champMethode:
			r.Methode = methode(v)
		case champChemin:
			r.poserChemin(v)
		case champCode:
			code, ok := lireCode(v)
			if !ok {
				return r, false
			}
			r.Code = code
		case champEnvoye:
			if o := lireOctets(v); o >= 0 {
				r.Envoye = o
			}
		case champRecu:
			if o := lireOctets(v); o >= 0 {
				r.Recu = o
			}
		case champDureeS, champDureeMS, champDureeUS, champDureeAmont:
			if x.champ == champDureeAmont {
				derriere.temps, derriere.vu = v, true
			}
			// nginx : « 0.012, 0.004 » quand plusieurs amonts : le premier.
			t, _, _ := strings.Cut(v, ",")
			d, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
			if err != nil || d < 0 {
				continue
			}
			switch x.champ {
			case champDureeMS:
				d /= 1000
			case champDureeUS:
				d /= 1e6
			}
			if x.champ == champDureeAmont {
				if dureeAmont < 0 {
					dureeAmont = d
				}
			} else if r.Duree < 0 {
				r.Duree = d
			}
		case champLogiciel:
			r.Logiciel = v
		case champEnteteAmont:
			derriere.entete, derriere.vu = v, true
		case champCodeAmont:
			derriere.code, derriere.vu = v, true
		}
	}
	if r.IP == "" || r.IP == "-" {
		r.IP = proxy
	}
	origineNginx(&r, derriere)
	if r.Duree < 0 {
		// Pas de durée totale : celle de l'application en tient lieu, sans
		// dire sa part (elle ferait toujours 100 %).
		r.Duree, r.DureeApp = dureeAmont, 0
	}
	return r, pos == len(ligne)
}
