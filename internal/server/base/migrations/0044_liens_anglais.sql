-- SPDX-License-Identifier: GPL-3.0-or-later
-- Migration 0044
-- : liens de l'interface en anglais (demande du 08/12, SPEC § 159) : un
-- modèle de message personnalisé qui pointe vers l'ancienne page des
-- coupures est corrigé (pas de redirection des anciens liens).
UPDATE reglages SET valeur = replace(valeur, '}}/coupures?', '}}/outages?')
 WHERE valeur LIKE '%}}/coupures?%';
