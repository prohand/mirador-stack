// SPDX-License-Identifier: GPL-3.0-or-later

//go:build race

package jsonborne

// avecCourse : tests lancés avec -race (la CI). Le détecteur d'accès
// concurrents gonfle les allocations (~80 octets par élément jeté, mesuré
// le 10/12) et ralentit le décodage d'environ 70 fois : petite réponse et
// pas de mesure de mémoire.
const avecCourse = true
