// SPDX-License-Identifier: GPL-3.0-or-later

// Package distant : ce que l'agent demande au serveur (configuration,
// enrôlement). DÉSACTIVÉ tant que le serveur n'existe pas (SPEC.md § 6.7).
//
// Principe : l'agent INTERROGE le serveur, rarement (toutes les 5 à 10 min,
// avec un délai aléatoire), avec une requête conditionnelle (ETag) qui ne
// transfère rien si rien n'a changé. Le serveur ne contacte jamais l'agent.
package distant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// ConfigDistante : réglages que le serveur PEUT changer. Tous les champs sont
// facultatifs (nil = garder la valeur locale). Ne figurent ici que des
// valeurs typées : aucune adresse de serveur, aucun chemin de fichier, aucun
// programme, aucune commande. Un champ inconnu fait refuser tout le document.
type ConfigDistante struct {
	Intervalle     *config.Duree `json:"intervalle,omitempty"`
	IntervalleLent *config.Duree `json:"intervalle_lent,omitempty"`

	TamponMetriques *int `json:"tampon_metriques,omitempty"`
	TamponLogs      *int `json:"tampon_logs,omitempty"`

	ExclureMontages   *string `json:"exclure_montages,omitempty"`
	ExclureTypesFS    *string `json:"exclure_types_fs,omitempty"`
	ExclureDisques    *string `json:"exclure_disques,omitempty"`
	ExclureInterfaces *string `json:"exclure_interfaces,omitempty"`

	Systemd        *bool     `json:"systemd,omitempty"`
	SystemdIgnorer *[]string `json:"systemd_ignorer,omitempty"`
	MisesAJour     *bool     `json:"mises_a_jour,omitempty"`

	// Surveillance choisie dans l'interface (SPEC.md § 19). Champs ajoutés
	// après la 0.2.11 : le serveur ne les envoie qu'aux agents qui annoncent
	// la capacité « surveillance » (un ancien agent refuserait le document).
	Temperatures       *bool     `json:"temperatures,omitempty"`
	DockerMetriques    *bool     `json:"docker_metriques,omitempty"`
	Ventilateurs       *bool     `json:"ventilateurs,omitempty"`
	ZFS                *bool     `json:"zfs,omitempty"`
	Mdraid             *bool     `json:"mdraid,omitempty"`
	SystemdValidation  *bool     `json:"systemd_validation,omitempty"`
	SystemdSurveiller  *[]string `json:"systemd_surveiller,omitempty"`
	EnvoyerPareFeu     *bool     `json:"envoyer_pare_feu,omitempty"`
	EnvoyerSmart       *bool     `json:"envoyer_smart,omitempty"`
	EnvoyerCertificats *bool     `json:"envoyer_certificats,omitempty"`

	// Éléments choisis un par un (SPEC.md § 21). Ajoutés après la 0.2.12 :
	// envoyés seulement aux agents qui annoncent la capacité « elements ».
	IgnorerDisques     *[]string `json:"ignorer_disques,omitempty"`
	IgnorerInterfaces  *[]string `json:"ignorer_interfaces,omitempty"`
	IgnorerMontages    *[]string `json:"ignorer_montages,omitempty"`
	CertificatsAjout   *[]string `json:"certificats_ajout,omitempty"`
	CertificatsIgnorer *[]string `json:"certificats_ignorer,omitempty"`

	// Fichiers et dossiers à surveiller (SPEC § 511) : envoyés seulement aux
	// agents qui annoncent la capacité « f ».
	FichiersSurveilles *[]string `json:"fichiers_surveilles,omitempty"`

	// Nœud Proxmox (SPEC.md § 23.7) : rythme de mesure des disques des VM
	// par l'assistant root. Ajouté en 0.2.22 : envoyé seulement aux agents
	// qui annoncent la capacité « proxmox ».
	ProxmoxDisques *config.Duree `json:"proxmox_disques,omitempty"`

	// Checks des modèles de surveillance (SPEC.md § 24.10) : valeurs typées,
	// jamais de commande. Envoyés seulement aux agents qui annoncent la
	// capacité « checks ».
	Checks *[]config.Check `json:"checks,omitempty"`
	// Collecteur : réglages de mirador-collector (capacité « collecteur »).
	Collecteur *config.Collecteur `json:"collecteur,omitempty"`

	Metriques     *bool     `json:"metriques,omitempty"` // non = logs seulement
	Journal       *bool     `json:"journal,omitempty"`
	LogsDocker    *bool     `json:"logs_docker,omitempty"`
	LogsDebit     *float64  `json:"logs_debit,omitempty"`
	LogsRafale    *float64  `json:"logs_rafale,omitempty"`
	LogsBruit     *string   `json:"logs_bruit,omitempty"`
	Masquage      *[]string `json:"masquage,omitempty"`
	MasquagePerso *[]string `json:"masquage_perso,omitempty"`

	NiveauLog *string `json:"niveau_log,omitempty"`

	// IPAM (SPEC § 158) : préfixe et MAC des adresses. Envoyé seulement aux
	// agents qui annoncent la capacité « ipam ».
	Ipam *bool `json:"ipam,omitempty"`
	// Voisins ARP / NDP (SPEC § 163). Envoyé seulement aux agents qui
	// annoncent la capacité « ipam_voisins ».
	IpamVoisins *bool `json:"ipam_voisins,omitempty"`
	// Baux DHCP locaux (SPEC § 167). Envoyé seulement aux agents qui
	// annoncent la capacité « ipam_dhcp ».
	IpamDhcp *bool `json:"ipam_dhcp,omitempty"`
	// Trafic web (SPEC § 219). Envoyé seulement aux agents qui annoncent la
	// capacité « web ».
	TraficWeb           *bool              `json:"trafic_web,omitempty"`
	TraficWebIgnorer    *[]string          `json:"trafic_web_ignorer,omitempty"`
	TraficWebSansDetail *bool              `json:"trafic_web_sans_detail,omitempty"`
	TraficWebAdresses   *string            `json:"trafic_web_adresses,omitempty"`
	TraficWebFormats    *map[string]string `json:"trafic_web_formats,omitempty"`
	TraficWebRepli      *[]config.RepliWeb `json:"trafic_web_repli,omitempty"`
	// Module Sauvegardes décoché (SPEC § 236.9). Envoyé seulement aux
	// agents Windows qui annoncent la capacité « sauvegardes ».
	SansSauvegardes *bool `json:"sans_sauvegardes,omitempty"`

	// Proxy sortant choisi dans l'interface (SPEC § 174) : http://hôte:port
	// ou « direct », sans identifiant. Envoyé seulement aux agents qui
	// annoncent la capacité « proxy ». Serveur injoignable par lui pendant
	// 5 min : retour au réglage local (Lien.surveillerProxy).
	Proxy *string `json:"proxy,omitempty"`

	// Intervalle de récupération de cette configuration (5 à 60 min).
	Recuperation *config.Duree `json:"recuperation,omitempty"`
}

// tailleMaxDocument : une configuration plus grosse est refusée. 2 Mio
// depuis le 12/12 (256 Kio avant) : un collecteur peut recevoir jusqu'à
// 1 000 sondes (~1,4 Mio au pire : cible, contenu et question au maximum).
// Lu une fois par configuration reçue, puis libéré.
const tailleMaxDocument = 2 << 20

// Decoder lit le document JSON en refusant tout champ inconnu.
func Decoder(r io.Reader) (*ConfigDistante, error) {
	var c ConfigDistante
	dec := json.NewDecoder(io.LimitReader(r, tailleMaxDocument))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("configuration distante illisible : %w", err)
	}
	if dec.More() {
		return nil, errors.New("configuration distante : contenu en trop après le document")
	}
	return &c, nil
}

// Appliquer renvoie la configuration locale complétée par les valeurs
// distantes, puis validée avec les MÊMES bornes que le fichier local. En cas
// d'erreur, la configuration actuelle est gardée telle quelle.
func Appliquer(base config.Agent, d *ConfigDistante) (config.Agent, error) {
	a := base
	if d.Intervalle != nil {
		a.Intervalle = time.Duration(*d.Intervalle)
	}
	if d.IntervalleLent != nil {
		a.IntervalleLent = time.Duration(*d.IntervalleLent)
	}
	// Un seul des deux vient du serveur, l'autre du fichier local : le
	// rythme lent suit, s'il devient plus rapide que l'autre. Sinon toute la
	// configuration distante était refusée, alors que le serveur, qui ne
	// connaît pas le fichier local, l'avait acceptée. Les deux reçus
	// ensemble doivent être justes.
	if (d.Intervalle == nil) != (d.IntervalleLent == nil) {
		a.IntervalleLent = max(a.IntervalleLent, a.Intervalle)
	}
	if d.ProxmoxDisques != nil {
		a.ProxmoxDisques = time.Duration(*d.ProxmoxDisques)
	}
	affecter(&a.Checks, d.Checks)
	affecter(&a.Collecteur, d.Collecteur)
	affecter(&a.TamponMetriques, d.TamponMetriques)
	affecter(&a.TamponLogs, d.TamponLogs)
	affecter(&a.ExclureMontages, d.ExclureMontages)
	affecter(&a.ExclureTypesFS, d.ExclureTypesFS)
	affecter(&a.ExclureDisques, d.ExclureDisques)
	affecter(&a.ExclureInterfaces, d.ExclureInterfaces)
	affecter(&a.Systemd, d.Systemd)
	affecter(&a.SystemdIgnorer, d.SystemdIgnorer)
	affecter(&a.MisesAJour, d.MisesAJour)
	affecter(&a.Temperatures, d.Temperatures)
	affecter(&a.DockerMetriques, d.DockerMetriques)
	affecter(&a.Ventilateurs, d.Ventilateurs)
	affecter(&a.ZFS, d.ZFS)
	affecter(&a.Mdraid, d.Mdraid)
	affecter(&a.SystemdValidation, d.SystemdValidation)
	affecter(&a.SystemdSurveiller, d.SystemdSurveiller)
	affecter(&a.EnvoyerPareFeu, d.EnvoyerPareFeu)
	affecter(&a.EnvoyerSmart, d.EnvoyerSmart)
	affecter(&a.EnvoyerCertificats, d.EnvoyerCertificats)
	affecter(&a.IgnorerDisques, d.IgnorerDisques)
	affecter(&a.IgnorerInterfaces, d.IgnorerInterfaces)
	affecter(&a.IgnorerMontages, d.IgnorerMontages)
	affecter(&a.CertificatsAjout, d.CertificatsAjout)
	affecter(&a.CertificatsIgnorer, d.CertificatsIgnorer)
	affecter(&a.FichiersSurveilles, d.FichiersSurveilles)
	affecter(&a.Metriques, d.Metriques)
	affecter(&a.Journal, d.Journal)
	affecter(&a.LogsDocker, d.LogsDocker)
	affecter(&a.LogsDebit, d.LogsDebit)
	affecter(&a.LogsRafale, d.LogsRafale)
	affecter(&a.LogsBruit, d.LogsBruit)
	affecter(&a.Masquage, d.Masquage)
	// Plancher local (revue du 28/11) : le serveur peut ajouter des modèles,
	// jamais retirer ceux des secrets (« "masquage": [] » ne coupe rien).
	a.CompleterMasquage()
	affecter(&a.MasquagePerso, d.MasquagePerso)
	affecter(&a.NiveauLog, d.NiveauLog)
	affecter(&a.Ipam, d.Ipam)
	affecter(&a.IpamVoisins, d.IpamVoisins)
	affecter(&a.IpamDhcp, d.IpamDhcp)
	affecter(&a.TraficWeb, d.TraficWeb)
	affecter(&a.TraficWebIgnorer, d.TraficWebIgnorer)
	affecter(&a.TraficWebSansDetail, d.TraficWebSansDetail)
	affecter(&a.TraficWebAdresses, d.TraficWebAdresses)
	affecter(&a.TraficWebFormats, d.TraficWebFormats)
	affecter(&a.TraficWebRepli, d.TraficWebRepli)
	affecter(&a.SansSauvegardes, d.SansSauvegardes)
	if d.Proxy != nil && *d.Proxy != "" {
		u, _, err := config.LireProxy(*d.Proxy)
		if err != nil {
			return base, fmt.Errorf("proxy : %w", err)
		}
		if u != nil && u.User != nil {
			// Un mot de passe ne voyage pas dans la configuration distante
			// (gardée en clair en base et chez chaque agent) : agent.conf.
			return base, errors.New("proxy : pas d'identifiant ici (MIRADOR_PROXY dans agent.conf)")
		}
		a.Proxy = *d.Proxy
	}
	if d.Recuperation != nil {
		r := time.Duration(*d.Recuperation)
		if r < 5*time.Minute || r > time.Hour {
			return base, fmt.Errorf("recuperation %s hors bornes (5 min à 1 h)", r)
		}
	}
	if err := a.Valider(); err != nil {
		return base, fmt.Errorf("configuration distante refusée : %w", err)
	}
	return a, nil
}

func affecter[T any](champ *T, valeur *T) {
	if valeur != nil {
		*champ = *valeur
	}
}

// Recuperateur interroge le serveur avec l'ETag de la dernière réponse.
type Recuperateur struct {
	URL    string // https://serveur/api/agent/v1/config
	Token  string
	Client *http.Client
	// Empreinte de la machine ('' : pas envoyée).
	Empreinte string
	// Attendre : demande gardée ouverte par le serveur jusqu'à un changement
	// (0 = réponse immédiate). Actualise : dernière demande « Actualiser »
	// déjà traitée (renvoyée au serveur).
	Attendre  time.Duration
	Actualise int64
	// Réponse : le serveur sait attendre ; numéro de sa dernière demande
	// « Actualiser » pour cette machine (0 = aucune).
	Attente    bool
	Actualiser int64
	// Direct (SPEC § 97) : DirectActif dit au serveur que les relevés partent
	// déjà ; Direct : secondes de direct demandées par le serveur (0 : aucune).
	DirectActif func() bool
	Direct      int
	// DirectReseau : le serveur ne demande que le réseau (page Bande
	// passante) ; faux avec un serveur qui ne connaît pas ce mode.
	DirectReseau bool
	// DirectWeb : la page Trafic web regarde (relevé du trafic web en plus).
	DirectWeb bool
	// DirectConteneurs : la page Conteneurs regarde (SPEC § 526).
	DirectConteneurs bool
	// DirectFiltre : la page Requêtes regarde, avec ce filtre (SPEC
	// § 219.16) ; nil sinon.
	DirectFiltre *protocole.FiltreDirect
	// WebOrigine : il comprend « qui a répondu » (SPEC § 599).
	WebOrigine bool
	// Essais de sondes (SPEC § 108) : AvecSonde envoie Sonde (dernière
	// demande faite) ; réponse : Sonder (la plus récente) et SonderNoms.
	AvecSonde  bool
	Sonde      int64
	Sonder     int64
	SonderNoms []string
	// « Vérifier maintenant » (SPEC § 127) : AvecVerif envoie Verifie
	// (dernière demande faite) ; réponse : Verifier (la plus récente).
	AvecVerif bool
	Verifie   int64
	Verifier  int64
	etag      string
}

// ErrInchange : le serveur a répondu 304 (rien n'a changé, rien transféré).
var ErrInchange = errors.New("configuration inchangée")

// Recuperer demande la configuration. Renvoie ErrInchange si l'ETag correspond.
func (r *Recuperateur) Recuperer(ctx context.Context) (*ConfigDistante, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.Token)
	req.Header.Set(protocole.EnteteProtocole, "1")
	req.Header.Set(protocole.EnteteVersion, version.Version)
	req.Header.Set(protocole.EnteteCapacites, Capacites)
	if r.Empreinte != "" {
		req.Header.Set(protocole.EnteteEmpreinte, r.Empreinte)
	}
	if r.etag != "" {
		req.Header.Set("If-None-Match", r.etag)
	}
	if r.DirectActif != nil && r.DirectActif() {
		req.Header.Set(protocole.EnteteDirectActif, "1")
	}
	if r.AvecSonde {
		req.Header.Set(protocole.EnteteSonde, strconv.FormatInt(r.Sonde, 10))
	}
	if r.AvecVerif {
		req.Header.Set(protocole.EnteteVerifie, strconv.FormatInt(r.Verifie, 10))
	}
	if r.Attendre > 0 {
		req.Header.Set(protocole.EnteteAttendre, strconv.Itoa(int(r.Attendre.Seconds())))
		req.Header.Set(protocole.EnteteActualise, strconv.FormatInt(r.Actualise, 10))
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	r.Attente = resp.Header.Get(protocole.EnteteAttente) == "1"
	r.Actualiser, _ = strconv.ParseInt(resp.Header.Get(protocole.EnteteActualiser), 10, 64)
	r.Direct, _ = strconv.Atoi(resp.Header.Get(protocole.EnteteDirect))
	r.DirectReseau, r.DirectWeb = protocole.LireModeDirect(resp.Header.Get(protocole.EnteteDirectMode))
	r.DirectConteneurs = protocole.LireModeConteneurs(resp.Header.Get(protocole.EnteteDirectMode))
	r.DirectFiltre = filtreRequetes(resp.Header)
	r.WebOrigine = resp.Header.Get(protocole.EnteteWebOrigine) == "1"
	r.Sonder, r.SonderNoms = protocole.LireSonder(resp.Header.Get(protocole.EnteteSonder))
	r.Verifier, _ = strconv.ParseInt(resp.Header.Get(protocole.EnteteVerifier), 10, 64)
	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil, ErrInchange
	case http.StatusOK:
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("configuration distante : HTTP %d", resp.StatusCode)
	}
	brut, err := io.ReadAll(io.LimitReader(resp.Body, tailleMaxDocument+1))
	if err != nil {
		return nil, err
	}
	if len(brut) > tailleMaxDocument {
		return nil, errors.New("configuration distante trop grosse")
	}
	c, err := Decoder(bytes.NewReader(brut))
	if err != nil {
		return nil, err
	}
	r.etag = resp.Header.Get("ETag")
	return c, nil
}

// Capacites : capacités annoncées au serveur (en-tête X-Mirador-Capacites) ;
// mirador-collector annonce les siennes au démarrage.
var Capacites = protocole.Capacites
