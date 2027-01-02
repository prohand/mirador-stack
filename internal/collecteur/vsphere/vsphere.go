// SPDX-License-Identifier: GPL-3.0-or-later

// Package vsphere : hôtes VMware ESXi (ou vCenter) lus par le collecteur
// avec l'API vSphere (SPEC § 214.8), en lecture seule (compte au rôle
// « Lecture seule »). Jamais d'action sur les VM.
//
// Séries (instance = équipement rattaché, job = « vsphere ») :
//
//	up                                          1 lu, 0 en échec
//	mirador_releve_erreur{motif}                en échec (heure)
//	mirador_vsphere_duree_secondes              durée de la lecture
//	mirador_vsphere_info{produit,api}           ESXi ou vCenter, version
//	mirador_vsphere_certificat_info{empreinte}  certificat vu
//	mirador_vsphere_hote_cpu_ratio{hote}        processeur utilisé (0 à 1)
//	mirador_vsphere_hote_memoire_octets{hote}   mémoire utilisée
//	mirador_vsphere_hote_memoire_max_octets{hote}
//	mirador_vsphere_banque_octets{banque,genre} capacité d'une banque de données
//	mirador_vsphere_banque_libre_octets{banque,genre}
//	mirador_vsphere_banque_accessible{banque}   1 montée, 0 inaccessible
//
// Invités, au format commun lu par le schéma réseau (plateforme = esxi) :
//
//	mirador_invite_info{plateforme,id,type,nom,systeme,outils}
//	mirador_invite_en_marche, mirador_invite_coeurs,
//	mirador_invite_memoire_max_octets, mirador_invite_memoire_octets,
//	mirador_invite_cpu_ratio, mirador_invite_instantanes,
//	mirador_invite_instantane_plus_ancien_horodatage
package vsphere

import (
	"context"
	"encoding/xml"
	"errors"
	"log/slog"
	"math"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

const (
	job          = "vsphere"
	longueurMax  = 64 // noms affichés (VM, système, banque)
	maxInstantan = 1000
)

// VM : une machine virtuelle lue.
type VM struct {
	ID, Nom, Systeme, Outils string
	Ref                      string // référence de la VM (vm-12, ou 12 sur un ESXi seul)
	Hote                     string // référence de l'hôte (host-12)
	EnMarche, Modele         bool
	Coeurs                   float64
	MemoireMax, Memoire      float64 // octets
	CPUMHz, CPUMaxMHz        float64
	Instantanes              int
	PlusAncien               time.Time // instantané le plus ancien
}

// Hote : un hôte ESXi lu.
type Hote struct {
	Ref, Nom, Produit   string
	CPUMHz, CPUMaxMHz   float64
	Memoire, MemoireMax float64 // octets
}

// Banque : une banque de données (datastore).
type Banque struct {
	Nom, Genre        string
	Capacite, Libre   float64
	Accessible, AEtat bool
}

// Releve : ce qu'une lecture a trouvé.
type Releve struct {
	Produit, API string
	VMs          []VM
	Hotes        []Hote
	Banques      []Banque
	Empreinte    string
}

// propre : texte affichable, sans caractère de contrôle, borné.
func propre(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > longueurMax {
		s = string(r[:longueurMax])
	}
	return s
}

// nombre : valeur numérique d'une propriété (0 si illisible).
func nombre(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return v
}

// outils : état des outils invité (VMware Tools) au format commun :
// « ok », « anciens » ou « absents » (vide : inconnu).
func outils(enMarche, versionStatut string) string {
	switch versionStatut {
	case "guestToolsNotInstalled":
		return "absents"
	case "guestToolsNeedUpgrade", "guestToolsSupportedOld", "guestToolsTooOld", "guestToolsBlacklisted":
		return "anciens"
	}
	switch enMarche {
	case "guestToolsRunning", "guestToolsExecutingScripts":
		return "ok"
	case "guestToolsNotRunning":
		return "absents"
	}
	return ""
}

// instantanes : nombre d'instantanés et date du plus ancien dans le XML
// d'un arbre « snapshot » (tests ; la lecture passe par valeur).
func instantanes(inner []byte) (int, time.Time) {
	var v valeur
	if xml.Unmarshal(append(append([]byte("<val>"), inner...), "</val>"...), &v) != nil {
		return 0, time.Time{}
	}
	return v.Instantanes, v.PlusAncien
}

// analyser : objets lus → relevé.
func analyser(objets []objet) *Releve {
	r := &Releve{}
	for _, o := range objets {
		p := map[string]propriete{}
		for _, x := range o.Props {
			p[x.Nom] = x
		}
		val := func(k string) string { return strings.TrimSpace(p[k].Val.Texte) }
		switch o.Ref.Type {
		case "VirtualMachine":
			v := VM{ID: propre(val("config.uuid")), Ref: propre(o.Ref.Valeur), Nom: propre(val("name")), Hote: val("runtime.host"),
				Modele: val("config.template") == "true", EnMarche: val("runtime.powerState") == "poweredOn",
				Coeurs: nombre(val("summary.config.numCpu")), MemoireMax: nombre(val("summary.config.memorySizeMB")) * (1 << 20),
				CPUMHz: nombre(val("summary.quickStats.overallCpuUsage")), CPUMaxMHz: nombre(val("summary.runtime.maxCpuUsage"))}
			if v.ID == "" {
				v.ID = v.Ref // VM sans uuid (rare) : sa référence
			}
			if v.EnMarche {
				v.Memoire = nombre(val("summary.quickStats.guestMemoryUsage")) * (1 << 20)
				v.Outils = outils(val("guest.toolsRunningStatus"), val("guest.toolsVersionStatus2"))
			}
			// Système : celui vu par les outils (plus précis), sinon celui
			// choisi à la création de la VM.
			if v.Systeme = propre(val("guest.guestFullName")); v.Systeme == "" {
				v.Systeme = propre(val("config.guestFullName"))
			}
			if s, ok := p["snapshot"]; ok {
				v.Instantanes, v.PlusAncien = s.Val.Instantanes, s.Val.PlusAncien
			}
			r.VMs = append(r.VMs, v)
		case "HostSystem":
			h := Hote{Ref: o.Ref.Valeur, Nom: propre(val("name")), Produit: propre(val("summary.config.product.fullName")),
				CPUMHz:     nombre(val("summary.quickStats.overallCpuUsage")),
				CPUMaxMHz:  nombre(val("summary.hardware.cpuMhz")) * nombre(val("summary.hardware.numCpuCores")),
				Memoire:    nombre(val("summary.quickStats.overallMemoryUsage")) * (1 << 20),
				MemoireMax: nombre(val("summary.hardware.memorySize"))}
			r.Hotes = append(r.Hotes, h)
		case "Datastore":
			_, aEtat := p["summary.accessible"]
			r.Banques = append(r.Banques, Banque{Nom: propre(val("summary.name")), Genre: propre(val("summary.type")),
				Capacite: nombre(val("summary.capacity")), Libre: nombre(val("summary.freeSpace")),
				Accessible: val("summary.accessible") == "true", AEtat: aEtat})
		}
	}
	return r
}

// retenirUUID : une VM dont l'hôte ne sait plus lire la configuration
// (« inaccessible ») n'a plus d'uuid pendant ce temps. Son dernier uuid
// connu est repris : elle garde son identifiant, et sa réplique ne prend pas
// sa place. Seulement les VM du relevé : la mémoire ne grossit pas.
func (r *Releve) retenirUUID(connus map[string]string) map[string]string {
	suite := make(map[string]string, len(r.VMs))
	for i := range r.VMs {
		v := &r.VMs[i]
		if v.Ref == "" {
			continue
		}
		if ancien := connus[v.Ref]; v.ID == v.Ref && ancien != "" {
			v.ID = ancien
		}
		if v.ID != v.Ref {
			suite[v.Ref] = v.ID
		}
	}
	return suite
}

// distinguer : un identifiant par VM. Une réplique Veeam a le même uuid que
// sa VM d'origine : une seule des deux était gardée, parfois la réplique
// éteinte (revue du 25/12, n° 30).
//
// La plus ancienne VM (plus petit numéro de référence) garde l'uuid seul :
// c'est l'identifiant qu'elle a déjà dans l'historique, et la réplique est
// créée après elle. Les autres : « uuid/référence ». Ni l'ordre de la liste,
// ni l'état allumé ou éteint ne comptent : même résultat à chaque relevé et
// après un redémarrage. Modèles (templates) à part : pas suivis.
func (r *Releve) distinguer() {
	premiere := map[string]string{} // uuid → référence qui le garde
	for _, v := range r.VMs {
		if ref, vu := premiere[v.ID]; !v.Modele && (!vu || avantRef(v.Ref, ref)) {
			premiere[v.ID] = v.Ref
		}
	}
	for i := range r.VMs {
		if v := &r.VMs[i]; !v.Modele && v.Ref != premiere[v.ID] {
			v.ID += "/" + v.Ref
		}
	}
}

// avantRef : « vm-9 » avant « vm-12 » (numéros croissants à la création).
func avantRef(a, b string) bool {
	numero := func(s string) uint64 {
		n, err := strconv.ParseUint(s[strings.LastIndexByte(s, '-')+1:], 10, 64)
		if err != nil {
			return math.MaxUint64 // forme inconnue : après les autres
		}
		return n
	}
	if na, nb := numero(a), numero(b); na != nb {
		return na < nb
	}
	return a < b
}

// Ajouter : séries d'un relevé.
func (r *Releve) Ajouter(b *metrics.Batch) {
	b.Add("mirador_vsphere_info", 1, metrics.L("produit", propre(r.Produit)), metrics.L("api", propre(r.API)))
	noms := map[string]string{}
	for _, h := range r.Hotes {
		noms[h.Ref] = h.Nom
		l := metrics.L("hote", h.Nom)
		if h.CPUMaxMHz > 0 {
			b.Add("mirador_vsphere_hote_cpu_ratio", min(h.CPUMHz/h.CPUMaxMHz, 1), l)
		}
		if h.MemoireMax > 0 {
			b.Add("mirador_vsphere_hote_memoire_octets", h.Memoire, l)
			b.Add("mirador_vsphere_hote_memoire_max_octets", h.MemoireMax, l)
		}
	}
	vues := map[string]bool{}
	for _, bq := range r.Banques {
		if bq.Nom == "" || vues[bq.Nom] {
			continue
		}
		vues[bq.Nom] = true
		l := metrics.L("banque", bq.Nom)
		if bq.Capacite > 0 {
			b.Add("mirador_vsphere_banque_octets", bq.Capacite, l, metrics.L("genre", bq.Genre))
			b.Add("mirador_vsphere_banque_libre_octets", bq.Libre, l, metrics.L("genre", bq.Genre))
		}
		if bq.AEtat {
			b.Add("mirador_vsphere_banque_accessible", vrai(bq.Accessible), l)
		}
	}
	ids := map[string]bool{}
	for _, v := range r.VMs {
		if v.Modele || v.ID == "" || ids[v.ID] { // modèles (templates) : pas des VM qui tournent
			continue
		}
		ids[v.ID] = true
		id := metrics.L("id", v.ID)
		b.Add("mirador_invite_info", 1, metrics.L("plateforme", "esxi"), id, metrics.L("type", "vm"),
			metrics.L("nom", v.Nom), metrics.L("systeme", v.Systeme), metrics.L("outils", v.Outils), metrics.L("hote", noms[v.Hote]))
		b.Add("mirador_invite_en_marche", vrai(v.EnMarche), id)
		if v.Coeurs > 0 {
			b.Add("mirador_invite_coeurs", v.Coeurs, id)
		}
		if v.MemoireMax > 0 {
			b.Add("mirador_invite_memoire_max_octets", v.MemoireMax, id)
		}
		if v.EnMarche {
			b.Add("mirador_invite_memoire_octets", v.Memoire, id)
			if v.CPUMaxMHz > 0 {
				b.Add("mirador_invite_cpu_ratio", min(v.CPUMHz/v.CPUMaxMHz, 1), id)
			}
		}
		b.Add("mirador_invite_instantanes", float64(v.Instantanes), id)
		if !v.PlusAncien.IsZero() {
			b.Add("mirador_invite_instantane_plus_ancien_horodatage", float64(v.PlusAncien.Unix()), id)
		}
	}
	if r.Empreinte != "" {
		b.Add("mirador_vsphere_certificat_info", 1, metrics.L("empreinte", r.Empreinte))
	}
}

func vrai(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// Lire : une lecture complète (session ouverte au besoin ; reprise une
// fois si l'hôte a fermé la session, ou perdu la vue, entre deux lectures).
//
// Revue du 16/12, SPEC § 230 : une session n'est jamais abandonnée sans
// Logout tant que l'hôte la connaît. Vue disparue : seule la vue est
// recréée. Autre erreur (réseau, délai) : session et vue gardées pour la
// lecture suivante. Identifiants refusés sur une session ouverte : Logout,
// puis nouveau Login à la lecture suivante.
func (c *client) Lire(ctx context.Context) (*Releve, error) {
	var objets []objet
	err := c.ouvrir(ctx)
	if err == nil {
		objets, err = c.lireObjets(ctx)
	}
	if errors.Is(err, errSession) || errors.Is(err, errVue) {
		if errors.Is(err, errSession) {
			// Session déjà fermée par l'hôte : rien à fermer.
			// Hôte peut-être redémarré après une mise à jour : sa version est
			// relue (avant, l'ancienne restait affichée, SPEC § 625).
			c.cookie, c.connecte, c.svc = "", false, nil
		}
		c.vue = ""
		if err = c.ouvrir(ctx); err == nil {
			objets, err = c.lireObjets(ctx)
		}
	}
	if err != nil {
		if errors.Is(err, errIdentifiants) && c.connecte {
			c.deconnecter()
		}
		return &Releve{Empreinte: c.epingle.Vue()}, err
	}
	r := analyser(objets)
	c.uuids = r.retenirUUID(c.uuids)
	r.distinguer()
	r.Produit, r.API = c.svc.About.FullName, c.svc.About.APIType
	r.Empreinte = c.epingle.Vue()
	return r, nil
}

// Tourner : une lecture par intervalle jusqu'à l'arrêt de ctx.
func Tourner(ctx context.Context, cfg config.VSphere, envoyer func(*metrics.Batch), journal *slog.Logger) {
	intervalle := time.Duration(cfg.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervalleVSphereDefaut
	}
	c := nouveauClient(cfg)
	defer c.fermer()
	t := time.NewTicker(intervalle)
	defer t.Stop()
	dernier := ""
	for {
		if !tour(ctx, cfg, c, envoyer, journal, &dernier) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tour : une lecture et son envoi ; faux si coupée par l'arrêt.
func tour(ctx context.Context, cfg config.VSphere, c *client, envoyer func(*metrics.Batch), journal *slog.Logger, dernier *string) bool {
	debut := time.Now()
	b := metrics.NewBatch(256, []metrics.Label{metrics.L("instance", cfg.Machine), metrics.L("job", job)})
	b.Reset(debut.UnixMilli())
	lctx, fin := context.WithTimeout(ctx, 90*time.Second)
	r, err := lireProtege(lctx, c)
	fin()
	if err != nil && ctx.Err() != nil {
		return false
	}
	texte := ""
	if err != nil {
		b.Add("up", 0)
		b.Add("mirador_releve_erreur", float64(time.Now().Unix()), metrics.L("motif", Motif(err)))
		texte = err.Error()
		if r != nil && r.Empreinte != "" { // certificat vu même en échec (épinglage)
			b.Add("mirador_vsphere_certificat_info", 1, metrics.L("empreinte", r.Empreinte))
		}
	} else {
		b.Add("up", 1)
		r.Ajouter(b)
	}
	if texte != *dernier && journal != nil {
		if err != nil {
			journal.Warn("vSphere : lecture en échec", "equipement", cfg.Machine, "erreur", err)
		} else {
			journal.Info("vSphere : lecture rétablie", "equipement", cfg.Machine)
		}
	}
	*dernier = texte
	b.Add("mirador_vsphere_duree_secondes", time.Since(debut).Seconds())
	envoyer(b)
	return true
}

// lireProtege : une panique (réponse mal formée) devient une erreur, le
// collecteur continue.
func lireProtege(ctx context.Context, c *client) (r *Releve, err error) {
	defer func() {
		if p := recover(); p != nil {
			r, err = nil, errReponse
		}
	}()
	return c.Lire(ctx)
}

// Motif : cause courte d'un échec (étiquette « motif »).
func Motif(err error) string {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errSecret):
		return "secret"
	case errors.Is(err, errIdentifiants):
		return "identifiants"
	case errors.Is(err, errDroits):
		return "droits"
	case errors.Is(err, errEmpreinte):
		return "empreinte"
	case errors.Is(err, errReponse), errors.Is(err, errSession), errors.Is(err, errVue):
		return "reponse"
	case errors.As(err, &dns):
		return "dns"
	case strings.Contains(err.Error(), "hors du LAN refusée"):
		return "hors_lan"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refuse"
	case errors.As(err, &ne) && ne.Timeout():
		return "injoignable"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "injoignable"
	case strings.Contains(err.Error(), "→ HTTP "):
		return "http"
	}
	return "autre"
}
