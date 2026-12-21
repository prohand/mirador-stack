// SPDX-License-Identifier: GPL-3.0-or-later

package entrants

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Formats des webhooks entrants (SPEC § 256). Chaque format lit le corps
// JSON envoyé par l'outil et le change en messages : « ouvre ou garde
// ouverte telle alerte » ou « termine-la ». Rien d'autre n'est possible :
// un message ne peut ni lancer une commande, ni changer un réglage.

// Formats connus.
const (
	FormatUptimeKuma   = "uptime-kuma"
	FormatAlertmanager = "alertmanager"
	FormatHetrixTools  = "hetrixtools"
	FormatJSON         = "json"
)

// InfoFormat : un format, tel que la page le présente.
type InfoFormat struct {
	Cle, Nom, Aide string
	// FinAnnoncee : l'outil prévient quand le problème est fini (sinon la
	// fin automatique ferme l'alerte).
	FinAnnoncee bool
}

// Formats : liste dans l'ordre de la page.
var Formats = []InfoFormat{
	{FormatUptimeKuma, "Uptime Kuma", "sondes UP / DOWN ; l'alerte se termine au retour", true},
	{FormatHetrixTools, "HetrixTools", "moniteurs en ligne / hors ligne et usage des serveurs", true},
	{FormatAlertmanager, "Alertmanager", "Prometheus, Grafana, vmalert (format Alertmanager)", true},
	{FormatJSON, "JSON simple", "tout outil : titre, état, gravité, machine", true},
}

// FormatConnu : le format existe-t-il ?
func FormatConnu(f string) bool {
	for _, x := range Formats {
		if x.Cle == f {
			return true
		}
	}
	return false
}

// NomFormat : nom lisible d'un format (la clé si inconnu).
func NomFormat(f string) string {
	for _, x := range Formats {
		if x.Cle == f {
			return x.Nom
		}
	}
	return f
}

// Message : ce qu'un corps reçu annonce pour une alerte.
type Message struct {
	Cle     string // identité : même clé, même alerte
	Titre   string
	Source  string // sonde, hôte, client : sert à trouver la machine
	Gravite string // critical, warning, info ; "" = celle du webhook
	Texte   string // détail (erreur, raison)
	Fin     bool   // le problème est fini
	// SansFin : l'outil ne préviendra pas de la fin (usage d'un serveur
	// HetrixTools, JSON sans état…) : l'alerte se ferme seule.
	SansFin bool
	// Ignorer : message lu mais sans effet (essai, sonde en attente) ;
	// Raison dit pourquoi (montré dans « Derniers messages »).
	Ignorer bool
	Raison  string
}

// Limites d'un message (un outil bavard ou malveillant ne remplit pas la base).
const (
	TailleMax     = 64 << 10 // corps
	MessagesMax   = 100      // alertes dans un même corps (Alertmanager groupe)
	longueurCle   = 200
	longueurTitre = 200
	longueurTexte = 1000
	longueurSrc   = 120
)

// ErrIllisible : corps qui n'est pas du JSON attendu.
var ErrIllisible = errors.New("corps illisible")

// Decoder : corps reçu → messages, selon le format du webhook.
func Decoder(format string, corps []byte) ([]Message, error) {
	corps = bytes.TrimSpace(corps)
	if len(corps) == 0 {
		return nil, fmt.Errorf("%w : corps vide", ErrIllisible)
	}
	var ms []Message
	var err error
	switch format {
	case FormatUptimeKuma:
		ms, err = lireUptimeKuma(corps)
	case FormatAlertmanager:
		ms, err = lireAlertmanager(corps)
	case FormatHetrixTools:
		ms, err = lireHetrixTools(corps)
	case FormatJSON:
		ms, err = lireJSON(corps)
	default:
		return nil, fmt.Errorf("format inconnu : %q", format)
	}
	if err != nil {
		return nil, err
	}
	if len(ms) > MessagesMax {
		return nil, fmt.Errorf("%w : %d alertes dans un message (%d au plus)", ErrIllisible, len(ms), MessagesMax)
	}
	for i := range ms {
		m := &ms[i]
		m.Titre = couper(propre(m.Titre), longueurTitre)
		m.Texte = couper(propre(m.Texte), longueurTexte)
		m.Source = couper(propre(m.Source), longueurSrc)
		m.Cle = couper(propre(m.Cle), longueurCle)
		if m.Cle == "" {
			m.Cle = couper(strings.Trim(m.Source+" · "+m.Titre, " ·"), longueurCle)
		}
		if m.Titre == "" {
			m.Titre = premier(m.Source, m.Cle, "alerte sans titre")
		}
		if !m.Ignorer && m.Cle == "" {
			m.Ignorer, m.Raison = true, "ni titre, ni source : rien à suivre"
		}
	}
	return ms, nil
}

// --- Uptime Kuma ---------------------------------------------------------------------
//
// Notification « Webhook » (corps « application/json ») :
//   {"heartbeat": {"status": 0, "msg": "timeout", …}, "monitor": {"id": 3, "name": "nas · HTTPS", "hostname": …, "url": …}, "msg": "…"}
// status : 0 = DOWN, 1 = UP, 2 = en attente, 3 = maintenance. Le bouton
// « Tester » envoie heartbeat et monitor à null.

func lireUptimeKuma(corps []byte) ([]Message, error) {
	var b struct {
		Heartbeat *struct {
			Status json.Number `json:"status"`
			Msg    string      `json:"msg"`
		} `json:"heartbeat"`
		Monitor *struct {
			ID       json.Number `json:"id"`
			Name     string      `json:"name"`
			Hostname string      `json:"hostname"`
			URL      string      `json:"url"`
		} `json:"monitor"`
		Msg string `json:"msg"`
	}
	if err := decoder(corps, &b); err != nil {
		return nil, err
	}
	if b.Heartbeat == nil || b.Monitor == nil {
		return []Message{{Ignorer: true, Raison: "essai reçu (bouton « Tester »)", Titre: b.Msg, Cle: "essai"}}, nil
	}
	nom := premier(b.Monitor.Name, b.Monitor.Hostname, hoteDe(b.Monitor.URL))
	m := Message{Cle: nom, Source: nom, Texte: b.Heartbeat.Msg}
	switch b.Heartbeat.Status.String() {
	case "0":
		m.Titre = nom + " ne répond plus"
	case "1":
		m.Titre, m.Fin = nom+" répond", true
	case "2":
		m.Titre, m.Ignorer, m.Raison = nom, true, "sonde en attente (pas encore DOWN)"
	case "3":
		m.Titre, m.Ignorer, m.Raison = nom, true, "sonde en maintenance"
	default:
		return nil, fmt.Errorf("%w : état %q inconnu", ErrIllisible, b.Heartbeat.Status)
	}
	return []Message{m}, nil
}

// --- Alertmanager -------------------------------------------------------------------
//
// Webhook « version 4 » : {"status": "firing", "alerts": [{"status": "firing"|"resolved",
// "labels": {"alertname", "severity", "instance"…}, "annotations": {"summary", "description"},
// "fingerprint": "…"}]}

func lireAlertmanager(corps []byte) ([]Message, error) {
	var b struct {
		Alerts []struct {
			Status      string            `json:"status"`
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
			Fingerprint string            `json:"fingerprint"`
		} `json:"alerts"`
	}
	if err := decoder(corps, &b); err != nil {
		return nil, err
	}
	if b.Alerts == nil {
		return nil, fmt.Errorf("%w : pas de liste « alerts »", ErrIllisible)
	}
	var ms []Message
	for _, a := range b.Alerts {
		nom := a.Labels["alertname"]
		src := premier(a.Labels["instance"], a.Labels["host"], a.Labels["hostname"], a.Labels["nodename"], a.Labels["job"])
		m := Message{
			Cle:     premier(a.Fingerprint, nom+"|"+cleEtiquettes(a.Labels)),
			Titre:   premier(a.Annotations["summary"], a.Annotations["title"], nom),
			Source:  hoteDe(src),
			Texte:   premier(a.Annotations["description"], a.Annotations["message"]),
			Gravite: gravite(a.Labels["severity"]),
			Fin:     strings.EqualFold(a.Status, "resolved"),
		}
		ms = append(ms, m)
	}
	return ms, nil
}

// cleEtiquettes : étiquettes triées (clé d'une alerte sans empreinte).
func cleEtiquettes(l map[string]string) string {
	k := make([]string, 0, len(l))
	for n, v := range l {
		k = append(k, n+"="+v)
	}
	sort.Strings(k)
	return strings.Join(k, ",")
}

// --- HetrixTools ----------------------------------------------------------------------
//
// Moniteur de disponibilité : {"monitor_id", "monitor_name", "monitor_target",
// "monitor_type", "monitor_status": "online"|"offline", "timestamp",
// "monitor_errors": {"Dallas": "timeout", …}}.
// Usage d'un serveur : {"monitor_id", "monitor_name", "timestamp",
// "resource_usage": {"resource_type": "cpu"|"ram"|"disk"|…, "current_usage": "24.60",
// "average_usage", "average_minutes"} ou {"resource_type": "agent"…, "error": "no data"}}.
// L'usage n'annonce pas de retour à la normale : fin automatique.

func lireHetrixTools(corps []byte) ([]Message, error) {
	var b struct {
		ID      string            `json:"monitor_id"`
		Nom     string            `json:"monitor_name"`
		Cible   string            `json:"monitor_target"`
		Type    string            `json:"monitor_type"`
		Statut  string            `json:"monitor_status"`
		Erreurs map[string]string `json:"monitor_errors"`
		Usage   *struct {
			Type    string          `json:"resource_type"`
			Actuel  json.RawMessage `json:"current_usage"`
			Moyenne json.RawMessage `json:"average_usage"`
			Minutes json.RawMessage `json:"average_minutes"`
			Erreur  json.RawMessage `json:"error"`
		} `json:"resource_usage"`
	}
	if err := decoder(corps, &b); err != nil {
		return nil, err
	}
	nom := premier(b.Nom, b.Cible, b.ID)
	if b.Usage != nil {
		typ := strings.ToLower(strings.TrimSpace(b.Usage.Type))
		m := Message{Cle: "usage:" + premier(b.ID, nom) + ":" + typ, Source: premier(b.Nom, hoteDe(b.Cible)), SansFin: true,
			Gravite: "warning"}
		if e := texteBrut(b.Usage.Erreur); e != "" {
			m.Titre, m.Texte = nom+" : "+libelleRessource(typ), e
			if typ == "agent" {
				m.Gravite = "critical"
			}
		} else {
			// Valeur au premier message dans le titre (il ne change plus tant
			// que l'alerte est ouverte) ; valeur actuelle dans le détail.
			m.Titre = nom + " : " + libelleRessource(typ) + " " + texteBrut(b.Usage.Actuel) + " %"
			m.Texte = "actuel " + texteBrut(b.Usage.Actuel) + " %"
			if moy := texteBrut(b.Usage.Moyenne); moy != "" {
				m.Texte += ", moyenne " + moy + " % sur " + premier(texteBrut(b.Usage.Minutes), "?") + " min"
			}
		}
		return []Message{m}, nil
	}
	if b.Statut == "" {
		return nil, fmt.Errorf("%w : ni « monitor_status », ni « resource_usage »", ErrIllisible)
	}
	m := Message{Cle: "dispo:" + premier(b.ID, nom), Source: premier(b.Nom, hoteDe(b.Cible))}
	switch strings.ToLower(b.Statut) {
	case "offline":
		m.Titre = nom + " hors ligne"
		lieux := make([]string, 0, len(b.Erreurs))
		for l := range b.Erreurs {
			lieux = append(lieux, l)
		}
		sort.Strings(lieux)
		for i, l := range lieux {
			if i == 6 {
				m.Texte += fmt.Sprintf(" ; et %d autres lieux", len(lieux)-6)
				break
			}
			if i > 0 {
				m.Texte += " ; "
			}
			m.Texte += l + " : " + b.Erreurs[l]
		}
	case "online":
		m.Titre, m.Fin = nom+" en ligne", true
	default:
		return nil, fmt.Errorf("%w : état %q inconnu", ErrIllisible, b.Statut)
	}
	return []Message{m}, nil
}

// libelleRessource : nom lisible d'une ressource HetrixTools.
func libelleRessource(t string) string {
	switch t {
	case "cpu":
		return "CPU"
	case "ram":
		return "mémoire"
	case "disk":
		return "disque"
	case "network_inbound":
		return "réseau entrant"
	case "network_outbound":
		return "réseau sortant"
	case "agent":
		return "agent sans données"
	case "drive health":
		return "santé des disques"
	case "raid":
		return "RAID"
	case "service":
		return "services arrêtés"
	}
	return premier(t, "ressource")
}

// texteBrut : valeur JSON (texte, nombre, liste de textes) lue comme texte.
func texteBrut(r json.RawMessage) string {
	if len(r) == 0 || string(r) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	var l []string
	if json.Unmarshal(r, &l) == nil {
		return strings.Join(l, ", ")
	}
	var n json.Number
	if json.Unmarshal(r, &n) == nil {
		return n.String()
	}
	return ""
}

// --- JSON simple ----------------------------------------------------------------------
//
// Un objet ou une liste d'objets ; noms français ou anglais :
//   titre|title|summary, etat|status|state, gravite|severity|level,
//   machine|host|hostname|source, cle|key|id, message|texte|text|description.
// État de fin : ok, up, resolved, recovered, closed, fini, resolu… ; sans
// état, l'alerte se ferme seule (fin automatique).

func lireJSON(corps []byte) ([]Message, error) {
	var liste []map[string]any
	if corps[0] == '[' {
		if err := decoder(corps, &liste); err != nil {
			return nil, err
		}
	} else {
		var un map[string]any
		if err := decoder(corps, &un); err != nil {
			return nil, err
		}
		liste = []map[string]any{un}
	}
	var ms []Message
	for _, o := range liste {
		champ := func(noms ...string) string {
			for _, n := range noms {
				for k, v := range o {
					if !strings.EqualFold(k, n) {
						continue
					}
					switch x := v.(type) {
					case string:
						return strings.TrimSpace(x)
					case float64:
						return strconv.FormatFloat(x, 'f', -1, 64)
					case bool:
						return strconv.FormatBool(x)
					}
				}
			}
			return ""
		}
		m := Message{
			Cle:     champ("cle", "clé", "key", "id", "fingerprint"),
			Titre:   champ("titre", "title", "summary", "nom", "name", "alert", "alertname"),
			Source:  hoteDe(champ("machine", "host", "hostname", "source", "instance")),
			Texte:   champ("message", "texte", "text", "description", "details", "msg"),
			Gravite: gravite(champ("gravite", "gravité", "severity", "level", "priority")),
		}
		etat := strings.ToLower(champ("etat", "état", "status", "state"))
		switch etat {
		case "":
			m.SansFin = true
		case "ok", "up", "resolved", "recovered", "closed", "close", "fini", "fin", "resolu", "résolu", "termine", "terminé",
			"0", "false", "success", "succeeded", "online", "normal":
			m.Fin = true
		}
		if m.Titre == "" && m.Texte != "" {
			m.Titre = m.Texte
		}
		ms = append(ms, m)
	}
	return ms, nil
}

// --- Aides ------------------------------------------------------------------------------

// decoder : JSON strict sur le type (nombres gardés tels quels).
func decoder(corps []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(corps))
	d.UseNumber()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%w : %v", ErrIllisible, err)
	}
	// Valeurs json.Number dans une map[string]any : en float64 pour les
	// lectures champ par champ (JSON simple).
	switch x := v.(type) {
	case *map[string]any:
		nombres(*x)
	case *[]map[string]any:
		for _, o := range *x {
			nombres(o)
		}
	}
	return nil
}

func nombres(o map[string]any) {
	for k, v := range o {
		if n, ok := v.(json.Number); ok {
			if f, err := n.Float64(); err == nil {
				o[k] = f
			}
		}
	}
}

// gravite : gravité lue (critical, warning, info) ; "" si inconnue.
func gravite(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical", "critique", "crit", "page", "error", "erreur", "high", "haute", "disaster", "fatal", "emergency", "alert":
		return "critical"
	case "warning", "warn", "avertissement", "attention", "medium", "moyenne", "average", "major", "minor":
		return "warning"
	case "info", "information", "low", "basse", "notice", "none":
		return "info"
	}
	return ""
}

// hoteDe : nom d'hôte d'une adresse (« https://nas.lan:5001/ » → « nas.lan »,
// « 10.0.0.2:9100 » → « 10.0.0.2 »).
func hoteDe(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	return strings.Trim(s, "[]")
}

// propre : texte sur une ligne, sans caractères de contrôle.
func propre(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// couper : au plus n octets, sans couper un caractère.
func couper(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

func premier(l ...string) string {
	for _, s := range l {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func texteSi(c bool, s string) string {
	if c {
		return s
	}
	return ""
}
