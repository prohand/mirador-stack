// SPDX-License-Identifier: GPL-3.0-or-later

// Package nompbs rend lisibles les noms de tâches de Proxmox Backup Server
// (SPEC § 421). Le nom d'origine reste la clé partout ; ici, l'affichage
// seulement : page, chronologie, texte des alertes.
package nompbs

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Desechapper : « s3\x2doffsite » → « s3-offsite ». PBS écrit l'identifiant
// des tâches à la manière de systemd (caractère hors lettres et chiffres →
// \xHH). L'agent ne décodait que « : » (\x3a) : un datastore avec un tiret
// (s3-offsite, next-offsite) ne retrouvait pas ses tâches de vérification et
// de nettoyage (retour du 18/12, SPEC § 238). Décodé ici, côté serveur : le
// nom des tâches déjà suivies ne change pas, et les anciens agents en
// profitent sans mise à jour.
func Desechapper(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Synchro : travail de synchronisation, « syncjob distant:datastore
// distant:datastore:espace:n° ». Distant « - » : entre deux datastores du
// même PBS.
type Synchro struct {
	Distant, De, Vers, Espace, Travail string
}

// Local : les deux datastores sont sur ce PBS.
func (s Synchro) Local() bool { return s.Distant == "-" }

// LireSynchro lit l'identifiant d'un syncjob ; ok faux s'il a une autre forme.
func LireSynchro(id string) (s Synchro, ok bool) {
	p := strings.Split(id, ":")
	if len(p) != 5 {
		return s, false
	}
	for i := range p {
		p[i] = lisible(p[i])
	}
	s = Synchro{Distant: p[0], De: p[1], Vers: p[2], Espace: p[3], Travail: p[4]}
	return s, s.Distant != "" && s.De != "" && s.Vers != ""
}

// Trajet : « local → next-offsite ». Avec un autre serveur, le journal
// ne dit pas dans quel sens vont les données : flèche double.
func (s Synchro) Trajet() string {
	vers := s.Vers
	if s.Espace != "" {
		vers += "/" + s.Espace
	}
	if s.Local() {
		return s.De + " → " + vers
	}
	return s.Distant + "/" + s.De + " ↔ " + vers
}

// Tache : nom à montrer pour « type identifiant ».
func Tache(nom string) string {
	typ, id, _ := strings.Cut(nom, " ")
	if typ == "syncjob" {
		if s, ok := LireSynchro(id); ok {
			return typ + " " + s.Trajet()
		}
	}
	return lisible(nom)
}

// lisible : décodé, sauf si le résultat contient un caractère invisible ou
// n'est plus du texte : le nom reste alors tel quel.
func lisible(s string) string {
	d := Desechapper(s)
	if !utf8.ValidString(d) || strings.ContainsFunc(d, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return s
	}
	return d
}
