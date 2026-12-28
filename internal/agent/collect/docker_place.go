// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/metrics"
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
	maxPlace      = 40 // images, et volumes, nommés au plus ; les totaux comptent tout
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
	lu   time.Time
	vues map[string]serieVue
}

type serieVue struct {
	nom       string
	etiquette []metrics.Label
}

// ajouterPlace : au plus une lecture par heure, même ratée.
func (d *Docker) ajouterPlace(b *metrics.Batch, conteneurs []conteneurListe, maintenant time.Time) {
	if !d.place.lu.IsZero() && maintenant.Sub(d.place.lu) < pasPlace {
		return
	}
	d.place.lu = maintenant
	ctx, annuler := context.WithTimeout(context.Background(), d.delai)
	defer annuler()

	images, cache, err := d.lireImages(ctx)
	if err != nil {
		if errors.Is(err, errDockerRefuse) {
			b.Add("mirador_docker_place_refusee", 1)
		}
		return
	}
	var volumes struct {
		Volumes []volumeDocker `json:"Volumes"`
	}
	errVolumes := d.get(ctx, volumesLibres, &volumes)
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
		envoyer("mirador_docker_image_inutile_octets", i.ID, float64(max(propre(i), 1)),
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
		vs := volumes.Volumes
		slices.SortFunc(vs, func(a, b volumeDocker) int { return cmp.Compare(a.Name, b.Name) })
		genre("volumes_inutiles", int64(len(vs)))
		for _, v := range vs[:min(len(vs), maxPlace)] {
			cree, _, _ := strings.Cut(v.CreatedAt, "T")
			envoyer("mirador_docker_volume_inutile", v.Name, 1, metrics.L("volume", v.Name[:min(len(v.Name), 200)]),
				metrics.L("projet", v.Labels["com.docker.compose.project"]), metrics.L("cree", cree[:min(len(cree), 10)]))
		}
	}
	for cle, s := range d.place.vues {
		if _, la := vues[cle]; !la && (errVolumes == nil || s.nom != "mirador_docker_volume_inutile") {
			b.Add(s.nom, 0, s.etiquette...)
		}
	}
	d.place.vues = vues
}

// propre : taille d'une image sans les couches partagées avec une autre.
func propre(i imageDocker) int64 {
	return max(i.Size-max(i.SharedSize, 0), 0)
}

// lireImages : images, et cache de construction qui ne sert pas (-1 :
// inconnu). « /system/df » limité aux images et au cache : depuis l'API 1.42
// (Docker 23). Avant, et chez Podman, Docker ignorerait la limite et
// mesurerait aussi les volumes : la liste simple suffit.
func (d *Docker) lireImages(ctx context.Context) (images []imageDocker, cache int64, err error) {
	if v := versionPlace(d.versionAPI); v != "" {
		var df struct {
			Images     []imageDocker `json:"Images"`
			BuildCache []struct {
				Size   int64 `json:"Size"`
				InUse  bool  `json:"InUse"`
				Shared bool  `json:"Shared"`
			} `json:"BuildCache"`
		}
		if err = d.get(ctx, v+requetePlace, &df); err == nil {
			for _, c := range df.BuildCache {
				if !c.InUse && !c.Shared {
					cache += c.Size
				}
			}
			return df.Images, cache, nil
		}
	}
	err = d.get(ctx, "/images/json", &images)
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
