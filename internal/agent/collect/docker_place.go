// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/gardien"
)

// Place prise par Docker pour rien (SPEC § 496), lue une fois par heure :
//
//	mirador_docker_place{genre}                 nombres et octets, voir ajouterPlace
//	mirador_docker_image_inutile_octets{id,image,cree}      image sans conteneur
//	mirador_docker_volume_inutile{volume,projet,cree}       1 : volume sans conteneur
//	mirador_docker_place_refusee                1 : le relais refuse la lecture
//
// Une image ou un volume parti depuis le relevé d'avant est envoyé une fois
// à 0. La taille des volumes n'est pas lue : Docker parcourrait tous leurs
// fichiers. L'agent n'efface rien.

const (
	pasPlace      = time.Hour
	delaiPlace    = 2 * time.Minute // par requête
	attentePlace  = 2 * time.Second // de la collecte, à chaque tour
	maxPlace      = 40              // images, et volumes, nommés au plus ; les totaux comptent tout
	requetePlace  = "/system/df?type=image&type=build-cache"
	volumesLibres = `/volumes?filters=%7B%22dangling%22%3A%5B%22true%22%5D%7D` // {"dangling":["true"]}
)

type imageDocker struct {
	ID         string   `json:"Id"`
	Tags       []string `json:"RepoTags"`
	Size       int64    `json:"Size"`
	SharedSize int64    `json:"SharedSize"` // -1 : pas calculé
	Containers int64    `json:"Containers"` // -1 : pas calculé
	Created    int64    `json:"Created"`
}

// Les options d'un volume (mot de passe d'un partage réseau possible), dans
// la même réponse, ne sont pas lues.
type volumeDocker struct {
	Name      string            `json:"Name"`
	CreatedAt string            `json:"CreatedAt"`
	Labels    map[string]string `json:"Labels"`
}

// placeDocker : ce qui a été envoyé au dernier relevé.
type placeDocker struct {
	lu     time.Time
	vues   map[string]serieVue
	arrive chan lecturePlace // lecture en cours ; nil : aucune
}

// lecturePlace : réponses de Docker, lues à part de la collecte.
type lecturePlace struct {
	images     []imageDocker
	cache      int64
	volumes    []volumeDocker
	err        error
	errVolumes error
}

type serieVue struct {
	nom       string
	etiquette []metrics.Label
}

// ajouterPlace : au plus une lecture par heure, même ratée. Docker peut mettre
// longtemps à mesurer des centaines d'images : la collecte attend un peu, puis
// prend la réponse à un tour suivant.
func (d *Docker) ajouterPlace(b *metrics.Batch, conteneurs []conteneurListe, maintenant time.Time) {
	if d.place.arrive == nil {
		if !d.place.lu.IsZero() && maintenant.Sub(d.place.lu) < pasPlace {
			return
		}
		d.place.lu = maintenant
		arrive := make(chan lecturePlace, 1) // jamais bloqué, même si personne ne lit
		d.place.arrive = arrive
		patient := &Docker{base: d.base, client: &http.Client{Transport: d.client.Transport}, versionAPI: d.versionAPI}
		go func() {
			lu := lecturePlace{err: errors.New("erreur imprévue")} // rendue même en cas d'erreur
			defer func() { arrive <- lu }()
			defer gardien.Rattraper("relevé : place de Docker")
			lu = patient.lirePlace()
		}()
	}
	var lu lecturePlace
	attente := time.NewTimer(attentePlace)
	defer attente.Stop()
	select {
	case lu = <-d.place.arrive:
		d.place.arrive = nil
	case <-attente.C:
		return
	}
	images, cache, errVolumes := lu.images, lu.cache, lu.errVolumes
	if lu.err != nil {
		if errors.Is(lu.err, errDockerRefuse) {
			b.Add("mirador_docker_place_refusee", 1)
		}
		return
	}
	b.Add("mirador_docker_place_refusee", bool01(errors.Is(errVolumes, errDockerRefuse)))

	vues := map[string]serieVue{}
	envoyer := func(nom, cle string, v float64, l ...metrics.Label) {
		b.Add(nom, v, l...)
		vues[nom+"\x00"+cle] = serieVue{nom, l}
	}
	// Le nom demandé compte aussi : selon le stockage de Docker, les deux
	// identifiants ne sont pas toujours les mêmes.
	servies := map[string]bool{}
	for _, c := range conteneurs {
		servies[c.ImgID], servies[c.Image] = true, true
	}
	var total, libre int64
	var libres []imageDocker
	for _, i := range images {
		total += propre(i)
		if i.Containers > 0 || servies[i.ID] || slices.ContainsFunc(i.Tags, func(t string) bool {
			return servies[t] || servies[strings.TrimSuffix(t, ":latest")]
		}) {
			continue
		}
		libre += propre(i)
		libres = append(libres, i)
	}
	slices.SortFunc(libres, func(a, b imageDocker) int {
		return cmp.Or(cmp.Compare(propre(b), propre(a)), cmp.Compare(a.ID, b.ID))
	})
	for _, i := range libres[:min(len(libres), maxPlace)] {
		nom := ""
		if len(i.Tags) > 0 && i.Tags[0] != "<none>:<none>" {
			nom = i.Tags[0][:min(len(i.Tags[0]), 200)]
		}
		cree := ""
		if i.Created > 0 {
			cree = time.Unix(i.Created, 0).UTC().Format(time.DateOnly)
		}
		// Au moins un octet : 0 veut dire « partie ».
		// Le nom fait partie de la clé : une image refaite prend le nom de
		// l'ancienne, qui doit repasser à 0 sous ce nom.
		envoyer("mirador_docker_image_inutile_octets", i.ID+"\x00"+nom, float64(max(propre(i), 1)),
			metrics.L("id", idImage(i.ID)), metrics.L("image", nom), metrics.L("cree", cree))
	}
	genre := func(g string, v int64) { b.Add("mirador_docker_place", float64(v), metrics.L("genre", g)) }
	genre("images", int64(len(images)))
	genre("images_octets", total)
	genre("images_inutiles", int64(len(libres)))
	genre("images_inutiles_octets", libre)
	if cache >= 0 {
		genre("cache_octets", cache)
	}
	if errVolumes == nil {
		vs := lu.volumes
		slices.SortFunc(vs, func(a, b volumeDocker) int { return cmp.Compare(a.Name, b.Name) })
		genre("volumes_inutiles", int64(len(vs)))
		for _, v := range vs[:min(len(vs), maxPlace)] {
			cree, _, _ := strings.Cut(v.CreatedAt, "T")
			cree = cree[:min(len(cree), 10)]
			projet := v.Labels["com.docker.compose.project"]
			envoyer("mirador_docker_volume_inutile", v.Name+"\x00"+projet+"\x00"+cree, 1, metrics.L("volume", v.Name[:min(len(v.Name), 200)]),
				metrics.L("projet", projet), metrics.L("cree", cree))
		}
	}
	for cle, s := range d.place.vues {
		if _, la := vues[cle]; !la && (errVolumes == nil || s.nom != "mirador_docker_volume_inutile") {
			b.Add(s.nom, 0, s.etiquette...)
		}
	}
	d.place.vues = vues
}

// lirePlace : les deux lectures, chacune avec son délai.
func (d *Docker) lirePlace() (r lecturePlace) {
	if r.images, r.cache, r.err = d.lireImages(); r.err != nil {
		return r
	}
	var v struct {
		Volumes []volumeDocker `json:"Volumes"`
	}
	r.errVolumes = d.getPatient(volumesLibres, &v)
	r.volumes = v.Volumes
	return r
}

func (d *Docker) getPatient(chemin string, v any) error {
	ctx, annuler := context.WithTimeout(context.Background(), delaiPlace)
	defer annuler()
	return d.get(ctx, chemin, v)
}

// propre : taille d'une image sans les couches partagées avec une autre.
func propre(i imageDocker) int64 {
	return max(i.Size-max(i.SharedSize, 0), 0)
}

// lireImages : images, et cache de construction qui ne sert pas (-1 :
// inconnu). « /system/df » limité aux images et au cache : depuis l'API 1.42
// (Docker 23). Avant, et chez Podman, Docker ignorerait la limite et
// mesurerait aussi les volumes : la liste simple suffit.
func (d *Docker) lireImages() (images []imageDocker, cache int64, err error) {
	if v := versionPlace(d.versionAPI); v != "" {
		var df struct {
			Images     []imageDocker `json:"Images"`
			BuildCache []struct {
				Size   int64 `json:"Size"`
				InUse  bool  `json:"InUse"`
				Shared bool  `json:"Shared"`
			} `json:"BuildCache"`
		}
		if err = d.getPatient(v+requetePlace, &df); err == nil {
			for _, c := range df.BuildCache {
				if !c.InUse && !c.Shared {
					cache += c.Size
				}
			}
			return df.Images, cache, nil
		}
	}
	err = d.getPatient("/images/json", &images)
	return images, -1, err
}

// versionPlace : début du chemin (« /v1.44 ») pour « /system/df », "" si le
// moteur est trop ancien. Pas plus que 1.44 : la réponse change en 1.52.
func versionPlace(api string) string {
	majeure, mineure, _ := strings.Cut(api, ".")
	n, err := strconv.Atoi(mineure)
	if majeure != "1" || err != nil || n < 42 {
		return ""
	}
	return "/v1." + strconv.Itoa(min(n, 44))
}
