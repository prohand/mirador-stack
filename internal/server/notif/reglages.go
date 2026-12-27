// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/heure"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/secrets"
)

// Modes.
const (
	Ombre = "ombre" // tout est calculé et noté, rien n'est envoyé (période en parallèle)
	Actif = "actif"
)

// Route : réglages d'envoi d'une gravité (comme les routes d'Alertmanager).
type Route struct {
	Attente    alertes.Duree `json:"attente"`    // group_wait : regroupe ce qui arrive ensemble
	Intervalle alertes.Duree `json:"intervalle"` // group_interval : écart mini entre deux messages d'un groupe
	Rappel     alertes.Duree `json:"rappel"`     // repeat_interval ; 0 = jamais
	Son        bool          `json:"son"`        // notification avec son (Telegram)
	// Escalade (SPEC § 30) : une alerte toujours pas prise en charge après
	// ce délai part aussi sur le canal de secours (une fois) ; 0 = coupée.
	Escalade alertes.Duree `json:"escalade,omitempty"`
}

// Reglages des notifications (clé « notifications » de la table reglages).
// La partie 3 y ajoute les canaux.
type Reglages struct {
	Mode       string           `json:"mode"`
	GrouperPar []string         `json:"grouper_par"`
	Routes     map[string]Route `json:"routes"` // par gravité : critical, warning, info
	// ReglesCourant : règles qui veulent dire « onduleur sur batterie »
	// (SPEC § 436) ; absent : celles fournies (Courantes).
	ReglesCourant []string `json:"regles_courant,omitempty"`
	ReglesPanne   []string `json:"regles_panne"`     // règles qui veulent dire « machine en panne » (dépendances)
	Lien          string   `json:"lien"`             // adresse de l'interface, pour le lien direct (https://…)
	Fuseau        string   `json:"fuseau"`           // heures affichées dans les messages
	Langue        string   `json:"langue,omitempty"` // langue des messages : « » (fr) ou « en » (SPEC § 159)
	Canaux        Canaux   `json:"canaux"`
	// SansExtraitsLogs : ne pas joindre les dernières lignes de logs aux
	// messages (SPEC § 41). Faux par défaut : les extraits sont joints.
	SansExtraitsLogs bool `json:"sans_extraits_logs,omitempty"`
	// Modeles : modèles des messages (SPEC § 82), clé « type » ou
	// « type:canal ». Vide : mise en forme de mirador.
	Modeles map[string]Modele `json:"modeles,omitempty"`
	// HeuresCalmes : avertissements et infos sans son la nuit (revue du
	// 29/11). Absente des réglages déjà en base : défaut 22 h – 7 h.
	HeuresCalmes *HeuresCalmes `json:"heures_calmes,omitempty"`
	// Destinataires : prévenus en plus pour les alertes d'un site ou d'un
	// groupe (SPEC § 205).
	Destinataires []Destinataire `json:"destinataires,omitempty"`
	// Condense : alertes « info » réunies en un message par jour (SPEC
	// § 224.13). Absent = désactivé.
	Condense *Condense `json:"condense,omitempty"`
}

// ReglagesDefaut : repris d'alertmanager.yml (SPEC § 4.7) ; mode ombre tant
// que vmalert et Alertmanager tournent.
func ReglagesDefaut() Reglages {
	m := alertes.Duree(time.Minute)
	return Reglages{
		Mode:       Ombre,
		GrouperPar: []string{"alertname", "instance"},
		Routes: map[string]Route{
			alertes.Critique:      {Attente: alertes.Duree(10 * time.Second), Intervalle: 5 * m, Rappel: 120 * m, Son: true},
			alertes.Avertissement: {Attente: alertes.Duree(30 * time.Second), Intervalle: 5 * m, Rappel: 720 * m},
			alertes.Info:          {Attente: alertes.Duree(30 * time.Second), Intervalle: 5 * m, Rappel: 720 * m},
		},
		ReglesPanne:  []string{"AgentMuet", "ProxmoxMuet", "OpnsenseMuet", "UnifiMuet", "SynologyInjoignable", "NasInjoignable", "OnduleurReseauInjoignable"},
		Fuseau:       heure.FuseauDefaut(), // SPEC § 167 : plus « Europe/Paris » en dur
		Canaux:       CanauxDefaut(),
		HeuresCalmes: func() *HeuresCalmes { h := HeuresCalmesDefaut(); return &h }(),
	}
}

// Masques : copie sans secret (affichage, audit).
func (r Reglages) Masques() Reglages {
	m := r
	m.Canaux = r.Canaux.Masques()
	return m
}

var reNomEtiquette = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)

// Valider vérifie les réglages.
func (r *Reglages) Valider() error {
	var errs []error
	if r.Mode != Ombre && r.Mode != Actif {
		errs = append(errs, fmt.Errorf("mode %q : ombre ou actif", r.Mode))
	}
	if len(r.GrouperPar) > 8 {
		errs = append(errs, errors.New("grouper_par : 8 étiquettes au plus"))
	}
	for _, e := range r.GrouperPar {
		if !reNomEtiquette.MatchString(e) {
			errs = append(errs, fmt.Errorf("grouper_par : étiquette %q invalide", e))
		}
	}
	for _, g := range []string{alertes.Critique, alertes.Avertissement, alertes.Info} {
		ro, ok := r.Routes[g]
		if !ok {
			errs = append(errs, fmt.Errorf("routes : %s manquante", g))
			continue
		}
		if a := time.Duration(ro.Attente); a < 0 || a > 10*time.Minute {
			errs = append(errs, fmt.Errorf("route %s : attente entre 0 et 10 min", g))
		}
		if i := time.Duration(ro.Intervalle); i < time.Minute || i > time.Hour {
			errs = append(errs, fmt.Errorf("route %s : intervalle entre 1 min et 1 h", g))
		}
		if p := time.Duration(ro.Rappel); p != 0 && (p < 10*time.Minute || p > 7*24*time.Hour) {
			errs = append(errs, fmt.Errorf("route %s : rappel 0 (jamais) ou entre 10 min et 7 j", g))
		}
	}
	if len(r.Routes) != 3 {
		errs = append(errs, errors.New("routes : critical, warning et info seulement"))
	}
	if len(r.ReglesPanne) > 32 {
		errs = append(errs, errors.New("regles_panne : 32 au plus"))
	}
	if len(r.ReglesCourant) > 32 {
		errs = append(errs, errors.New("regles_courant : 32 au plus"))
	}
	if r.Lien != "" {
		u, err := url.Parse(r.Lien)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
			errs = append(errs, errors.New("lien : adresse https://… de l'interface, sans paramètre"))
		}
		r.Lien = strings.TrimSuffix(r.Lien, "/")
	}
	if _, err := time.LoadLocation(r.Fuseau); err != nil || r.Fuseau == "" {
		errs = append(errs, fmt.Errorf("fuseau %q inconnu", r.Fuseau))
	}
	// Chaque canal décrit est toujours vérifié. Le principal doit être
	// configuré dès qu'on passe en mode actif (ou qu'un secours est choisi).
	errs = append(errs, r.Canaux.Valider(r.Mode == Actif || r.Canaux.Secours != ""))
	if r.HeuresCalmes != nil {
		if err := r.HeuresCalmes.Valider(); err != nil {
			errs = append(errs, err)
		}
	}
	if r.Condense != nil {
		if err := r.Condense.Valider(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := validerModeles(r.Modeles); err != nil {
		errs = append(errs, err)
	}
	if err := validerDestinataires(r.Destinataires); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

const cleReglages = "notifications"

// LireReglages : réglages en base, ou les défauts.
func LireReglages(ctx context.Context, db *sql.DB) (Reglages, error) {
	r := ReglagesDefaut()
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleReglages).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	dec := json.NewDecoder(strings.NewReader(v))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, fmt.Errorf("réglages des notifications abîmés en base : %w", err)
	}
	// NasInjoignable a remplacé SynologyInjoignable (modèle Synology) : une
	// liste enregistrée avant l'ignorait, et un NAS éteint ne comptait plus
	// comme une panne (SPEC § 436).
	if len(r.ReglesPanne) < 32 && slices.Contains(r.ReglesPanne, "SynologyInjoignable") && !slices.Contains(r.ReglesPanne, "NasInjoignable") {
		r.ReglesPanne = append(r.ReglesPanne, "NasInjoignable")
	}
	// De même pour l'onduleur réseau (SPEC § 437), pour qui suit déjà les NAS.
	if len(r.ReglesPanne) < 32 && slices.Contains(r.ReglesPanne, "NasInjoignable") && !slices.Contains(r.ReglesPanne, "OnduleurReseauInjoignable") {
		r.ReglesPanne = append(r.ReglesPanne, "OnduleurReseauInjoignable")
	}
	// SPEC § 181 (revue du 10/12) : un canal au réglage devenu invalide
	// (contrôle renforcé depuis son enregistrement) ne bloque pas la
	// lecture : le postier l'écarte et le signale, les pages restent
	// ouvertes pour le corriger. L'enregistrement, lui, reste strict.
	if err := r.Valider(); err != nil && !seulementCanaux(err) {
		return r, err
	}
	return r, nil
}

// seulementCanaux : toutes les erreurs portent sur le réglage d'un canal
// (erreurCanal) ?
func seulementCanaux(err error) bool {
	if err == nil {
		return true
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range j.Unwrap() {
			if !seulementCanaux(e) {
				return false
			}
		}
		return true
	}
	_, ok := err.(*erreurCanal)
	return ok
}

// EcrireReglages enregistre des réglages vérifiés (audit avant / après,
// sans secret). Les secrets donnés en clair sont chiffrés avec cle ; « *** »
// garde le secret déjà enregistré.
// pourAudit : réglages sans secret pour l'audit, lisible par les comptes
// « lecture » : le sujet ntfy (chemin de l'adresse, secret quand il n'y a
// pas de jeton) est masqué aussi (relecture du 21/11 : la page le cachait,
// l'audit non).
func pourAudit(r Reglages) Reglages {
	m := r.Masques()
	if m.Canaux.Ntfy != nil && m.Canaux.Ntfy.URL != "" {
		n := *m.Canaux.Ntfy
		if u, err := url.Parse(n.URL); err == nil && u.Host != "" {
			n.URL = u.Scheme + "://" + u.Host + "/***"
		} else {
			n.URL = "***"
		}
		m.Canaux.Ntfy = &n
	}
	// Sujet ntfy d'un destinataire : même secret (SPEC § 313).
	if len(m.Destinataires) > 0 {
		l := slices.Clone(m.Destinataires)
		for i := range l {
			if l[i].Canal == NomNtfy {
				l[i].Adresse = secrets.Masque
			}
		}
		m.Destinataires = l
	}
	return m
}

// AuditSansSujet : ligne d'audit déjà gardée, sujets ntfy des destinataires
// masqués (nettoyage au démarrage, SPEC § 313). Rend le texte tel quel s'il
// n'y a rien à masquer.
func AuditSansSujet(texte string) string {
	var m map[string]any
	if json.Unmarshal([]byte(texte), &m) != nil {
		return texte
	}
	l, _ := m["destinataires"].([]any)
	change := false
	for _, e := range l {
		if d, ok := e.(map[string]any); ok && d["canal"] == NomNtfy && d["adresse"] != secrets.Masque {
			d["adresse"], change = secrets.Masque, true
		}
	}
	if !change {
		return texte
	}
	b, err := json.Marshal(m)
	if err != nil {
		return texte
	}
	return string(b)
}

func EcrireReglages(ctx context.Context, db *sql.DB, r Reglages, cle []byte, qui string, t time.Time) error {
	avant, err := LireReglages(ctx, db)
	if err != nil {
		return err
	}
	if r.Canaux, err = PreparerSecrets(r.Canaux, avant.Canaux, cle); err != nil {
		return err
	}
	if err := r.Valider(); err != nil {
		return err
	}
	brutAvant, _ := json.Marshal(pourAudit(avant))
	masque, _ := json.Marshal(pourAudit(r))
	brut, _ := json.Marshal(r)
	return ecrire(ctx, db, "notif", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			cleReglages, string(brut), t.Unix(), qui); err != nil {
			return err
		}
		return auditer(ctx, tx, qui, "reglages_notifications", cleReglages, string(brutAvant), string(masque), t)
	})
}
