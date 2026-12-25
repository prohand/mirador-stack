// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"errors"
	"fmt"
	"time"

	"mirador-stack/internal/server/alertes"
)

// HeuresCalmes (revue du 29/11) : pendant cette plage, les messages
// « avertissement » et « info » partent sans son. Les alertes critiques
// sonnent toujours. Rien n'est retardé ni supprimé : seul le son change.
type HeuresCalmes struct {
	Actif bool   `json:"actif"`
	Debut string `json:"debut"` // « 22:00 » (heure du fuseau des réglages)
	Fin   string `json:"fin"`   // « 07:00 » ; plus tôt que Debut = la plage passe minuit
}

// HeuresCalmesDefaut : 22 h – 7 h, activées (choix de l'utilisateur du 29/11).
func HeuresCalmesDefaut() HeuresCalmes {
	return HeuresCalmes{Actif: true, Debut: "22:00", Fin: "07:00"}
}

// minutes : « HH:MM » → minutes depuis minuit.
func minutes(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("heure %q : format HH:MM attendu", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Valider vérifie les deux heures (même si la plage est désactivée : une
// valeur fausse ne doit pas rester en base).
func (h HeuresCalmes) Valider() error {
	d, err1 := minutes(h.Debut)
	f, err2 := minutes(h.Fin)
	if err := errors.Join(err1, err2); err != nil {
		return fmt.Errorf("heures calmes : %w", err)
	}
	if d == f {
		return errors.New("heures calmes : début et fin identiques")
	}
	return nil
}

// Contient dit si t (lu dans le fuseau loc) tombe dans la plage. Début
// compris, fin exclue.
func (h HeuresCalmes) Contient(t time.Time, loc *time.Location) bool {
	if !h.Actif {
		return false
	}
	d, err1 := minutes(h.Debut)
	f, err2 := minutes(h.Fin)
	if err1 != nil || err2 != nil || d == f {
		return false
	}
	if loc != nil {
		t = t.In(loc)
	}
	m := t.Hour()*60 + t.Minute()
	if d < f { // plage dans la journée (ex. 12:00 – 14:00)
		return m >= d && m < f
	}
	return m >= d || m < f // plage qui passe minuit (ex. 22:00 – 07:00)
}

// sansSonLaNuit coupe le son d'un message non critique pendant les heures
// calmes. Les critiques gardent leur son.
func (r *Reglages) sansSonLaNuit(m *Message, t time.Time) {
	if m == nil || !m.Son || m.Gravite == alertes.Critique || r.HeuresCalmes == nil {
		return
	}
	if r.HeuresCalmes.Contient(t, r.fuseauCalme()) {
		m.Son = false
	}
}

func (r *Reglages) fuseauCalme() *time.Location {
	if loc, err := time.LoadLocation(r.Fuseau); err == nil {
		return loc
	}
	return time.Local
}

// auCalme dit si ce message, envoyé à t, doit rester silencieux (revue du
// 25/12). « Son » ne suffit pas : ntfy, Gotify et Pushover sonnent d'après la
// priorité, tirée de la gravité, et un avertissement réveillait la nuit. La
// priorité ne baisse que pendant les heures calmes : le jour, un
// avertissement (« sans son » par défaut, réglage pensé pour Telegram) garde
// la sienne. Les alertes critiques et leurs rappels sonnent toujours ; leur
// fin, non.
func (r *Reglages) auCalme(m *Message, t time.Time) bool {
	if r.HeuresCalmes == nil || (m.Gravite == alertes.Critique && m.Type != TypeResolution) {
		return false
	}
	return r.HeuresCalmes.Contient(t, r.fuseauCalme())
}
