// SPDX-License-Identifier: GPL-3.0-or-later

//go:build race

package leazone

// avecCourse : tests lancés avec -race (la CI). Le détecteur d'accès
// concurrents gonfle les allocations et ralentit beaucoup le décodage
// (une réponse de 8 Mio : ~25 s) : petite réponse et pas de mesure de
// mémoire.
const avecCourse = true
