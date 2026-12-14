// The second half of the schema Visum 0.3.2 shipped (migration 23, BASE): its last tables, its indexes, its views and
// the two triggers of the full-text index. The text is the Python one byte for byte (assistant/noyau/schema.py,
// MIGRATIONS[BASE]): never edit it; a change of schema is a new migration.

package store

// baseSQLTail is the second half of BaseSQL, from the table historique to the end.
//
//nolint:misspell // the shared French DDL of the Python schema, byte for byte
const baseSQLTail = `CREATE TABLE "historique" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  table_nom TEXT NOT NULL, ligne_id INTEGER NOT NULL, champ TEXT NOT NULL, avant TEXT, apres TEXT,
  par TEXT NOT NULL DEFAULT 'code' CHECK (par IN ('code','assistant','titulaire')),
  parole_id INTEGER REFERENCES parole(id), le TEXT NOT NULL
);

CREATE TABLE "mandat" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  titre TEXT NOT NULL, texte TEXT,
  origine TEXT NOT NULL CHECK (origine IN ('titulaire','suggere','assistant','import')),
  etat TEXT NOT NULL DEFAULT 'propose' CHECK (etat IN ('propose','actif','refuse','revoque','expire')),
  parole_id INTEGER REFERENCES parole(id), actif_du TEXT, expire_le TEXT,
  supervision TEXT NOT NULL DEFAULT 'compte_rendu_chaque'
    CHECK (supervision IN ('compte_rendu_chaque','compte_rendu_point','aucun','selon_phase')),
  justification TEXT, ticket TEXT
, engagement INTEGER NOT NULL DEFAULT 0 CHECK (engagement IN (0,1)));

CREATE TABLE "reveil" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  le TEXT NOT NULL, agent TEXT NOT NULL,
  motif TEXT NOT NULL CHECK (motif IN ('titulaire','canal_auto','urgent','message_entrant','sujet_a_cadrer','point','sante','relance')),
  detail TEXT, notify_ok INTEGER, notify_detail TEXT, pris_en_compte_le TEXT,
  suite TEXT CHECK (suite IN ('agi','rien'))
);

CREATE TABLE "style_titulaire" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_id INTEGER REFERENCES personne(id), groupe_id INTEGER REFERENCES groupe(id),
  canal_type TEXT CHECK (canal_type IS NULL OR canal_type IN
    ('conversation_mail','chat_1a1','chat_groupe','canal_equipe','notes','agenda')),
  canal_id INTEGER REFERENCES canal(id), sujet_id INTEGER REFERENCES sujet(id),
  tutoiement TEXT NOT NULL DEFAULT 'inconnu' CHECK (tutoiement IN ('tu','vous','variable','inconnu')),
  registre TEXT NOT NULL DEFAULT 'inconnu'
    CHECK (registre IN ('familier','cordial','neutre','formel','technique','inconnu')),
  longueur TEXT NOT NULL DEFAULT 'inconnu' CHECK (longueur IN ('courte','moyenne','detaillee','variable','inconnu')),
  ouverture TEXT, cloture TEXT,
  emojis TEXT NOT NULL DEFAULT 'inconnu' CHECK (emojis IN ('jamais','rare','frequent','inconnu')),
  langue TEXT, notes TEXT,
  exemples TEXT CHECK (exemples IS NULL OR json_valid(exemples)),
  confiance TEXT NOT NULL DEFAULT 'faible' CHECK (confiance IN ('faible','moyenne','haute')),
  source TEXT NOT NULL CHECK (source IN ('observe','deduit','suppose','dit_titulaire')),
  statut TEXT NOT NULL DEFAULT 'propose' CHECK (statut IN ('propose','valide','refuse')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES "style_titulaire"(id),
  CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL),
  CHECK (statut <> 'valide' OR (source = 'dit_titulaire' AND parole_id IS NOT NULL))
);

CREATE TABLE "reunion_decision" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  cle TEXT NOT NULL, evenement_id INTEGER REFERENCES evenement(id), ical_uid TEXT,
  decision TEXT NOT NULL CHECK (decision IN
    ('j_y_vais','je_n_y_vais_pas_sans_repondre','je_decline','je_delegue','a_decider','provisoire')),
  raison TEXT,
  source TEXT NOT NULL CHECK (source IN ('dit_titulaire','assistant')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES reunion_decision(id),
  CHECK (evenement_id IS NOT NULL OR ical_uid IS NOT NULL),
  CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL)
);

CREATE TABLE "message_reaction" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  message_id INTEGER NOT NULL REFERENCES message(id),
  reaction TEXT NOT NULL, compte_id TEXT NOT NULL, nom TEXT, personne_id INTEGER REFERENCES personne(id),
  emetteur TEXT NOT NULL CHECK (emetteur IN ('titulaire','assistant','autrui')),
  le TEXT, vu_le TEXT NOT NULL, retiree_le TEXT,
  UNIQUE (message_id, compte_id, reaction)
);

CREATE TABLE "lien" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL,
  systeme TEXT NOT NULL,
  type TEXT NOT NULL, valeur TEXT NOT NULL, libelle TEXT
);

CREATE TABLE "parole" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  canal_fil INTEGER NOT NULL, canal_msg INTEGER NOT NULL, auteur TEXT, dite_le TEXT,
  citation TEXT,
  statut_verif TEXT NOT NULL CHECK (statut_verif IN ('verifiee','introuvable','auteur_faux','non_verifiee')),
  verifiee_le TEXT, source TEXT NOT NULL DEFAULT 'bridge', ref_externe TEXT,
  UNIQUE (canal_fil, canal_msg)
);

CREATE TABLE espace (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          slug TEXT NOT NULL UNIQUE,
          nom TEXT NOT NULL,
          categorie TEXT NOT NULL DEFAULT 'pro' CHECK (categorie IN ('perso','pro','autre')),
          actif INTEGER NOT NULL DEFAULT 1 CHECK (actif IN (0,1))
        );

CREATE TABLE compte (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          slug TEXT NOT NULL UNIQUE,
          espace_id INTEGER NOT NULL REFERENCES espace(id),
          provider TEXT NOT NULL,
          identifiant TEXT,
          envoi_mode TEXT NOT NULL DEFAULT 'brouillon' CHECK (envoi_mode IN ('brouillon','direct')),
          actif INTEGER NOT NULL DEFAULT 1 CHECK (actif IN (0,1))
        );

CREATE TABLE "identite" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          personne_id INTEGER NOT NULL REFERENCES personne(id),
          systeme TEXT NOT NULL,
          type TEXT NOT NULL,
          valeur TEXT NOT NULL,
          valide_du TEXT NOT NULL,
          valide_au TEXT,
          remplace_id INTEGER REFERENCES identite(id),
          outil TEXT,
          espace_id INTEGER REFERENCES espace(id)
        );

CREATE TABLE "canal" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          systeme TEXT NOT NULL,
          type TEXT NOT NULL CHECK (type IN ('conversation_mail','chat_1a1','chat_groupe','canal_equipe','notes','agenda')),
          ref_externe TEXT NOT NULL,
          titre TEXT,
          chaud_jusqu_a TEXT,
          reactif_jusqu_a TEXT,
          compte_id INTEGER REFERENCES compte(id),
          espace_id INTEGER REFERENCES espace(id),
          outil TEXT,
          droits TEXT NOT NULL DEFAULT 'ecriture' CHECK (droits IN ('lecture','ecriture')),
          UNIQUE (systeme, compte_id, ref_externe)
        );

CREATE TABLE "evenement" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          ref_evenement TEXT NOT NULL,
          ical_uid TEXT,
          sujet TEXT,
          debut TEXT,
          fin TEXT,
          organisateur_id INTEGER REFERENCES personne(id),
          organisateur_nom TEXT,
          en_ligne INTEGER NOT NULL DEFAULT 0,
          annule INTEGER NOT NULL DEFAULT 0,
          modifie_source_le TEXT,
          dossier_id INTEGER REFERENCES dossier(id),
          signature TEXT,
          reponse_titulaire TEXT
            CHECK (reponse_titulaire IS NULL OR reponse_titulaire IN ('none','organizer','tentativelyAccepted','accepted','declined','notResponded')),
          est_organisateur INTEGER NOT NULL DEFAULT 0 CHECK (est_organisateur IN (0,1)),
          montre_comme TEXT,
          toute_journee INTEGER NOT NULL DEFAULT 0 CHECK (toute_journee IN (0,1)),
          type_evenement TEXT,
          signature_agenda TEXT,
          bloc INTEGER NOT NULL DEFAULT 0 CHECK (bloc IN (0,1)),
          vu_le TEXT,
          agenda_id TEXT,
          agenda_nom TEXT,
          canal_id INTEGER REFERENCES canal(id),
          compte_id INTEGER REFERENCES compte(id),
          espace_id INTEGER REFERENCES espace(id),
          UNIQUE (canal_id, ref_evenement)
        );

CREATE TABLE "curseur" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          systeme TEXT NOT NULL,
          cle TEXT NOT NULL,
          valeur TEXT,
          maj_le TEXT,
          compte_id INTEGER NOT NULL DEFAULT 0,
          UNIQUE (systeme, compte_id, cle)
        );

CREATE INDEX confiance_pers ON confiance (personne_id);

CREATE INDEX canal_membre_c ON canal_membre (canal_id);

CREATE INDEX message_statut_m ON message_statut (message_id);

CREATE INDEX preflight_etat ON preflight (etat, expire_le);

CREATE UNIQUE INDEX preflight_envoi ON preflight (envoi_id) WHERE envoi_id IS NOT NULL;

CREATE INDEX message_destinataire_m ON message_destinataire (message_id);

CREATE INDEX message_destinataire_p ON message_destinataire (personne_id);

CREATE UNIQUE INDEX message_destinataire_u ON message_destinataire (message_id, COALESCE(lower(mail),''), COALESCE(nom,''), role);

CREATE UNIQUE INDEX agenda_lien_u ON agenda_lien (bloc_evenement_id, invitation_evenement_id);

CREATE INDEX agenda_lien_inv ON agenda_lien (invitation_evenement_id);

CREATE INDEX fusion_personne_absorbe ON fusion_personne (absorbe_id);

CREATE UNIQUE INDEX embedding_u ON embedding (objet_table, objet_id, modele);

CREATE INDEX embedding_modele ON embedding (modele, objet_table);

CREATE UNIQUE INDEX envoi_reel_unique ON envoi (proposition_id)
  WHERE simule=0 AND proposition_id IS NOT NULL AND type='message';

CREATE UNIQUE INDEX envoi_agenda_en_cours ON envoi (cle_agenda)
  WHERE type='agenda' AND simule=0 AND http IS NULL AND cle_agenda IS NOT NULL;

CREATE INDEX envoi_agenda_evt ON envoi (evenement_id) WHERE type='agenda';

CREATE UNIQUE INDEX envoi_mail_en_cours ON envoi (cle_mail)
  WHERE type='mail' AND simule=0 AND http IS NULL AND cle_mail IS NOT NULL;

CREATE INDEX envoi_mail_cle ON envoi (cle_mail) WHERE type='mail';

CREATE INDEX signal_apprentissage_etat ON signal_apprentissage (etat, jusqu_a);

CREATE INDEX alias_norm ON personne_alias (alias_normalise);

CREATE INDEX fait_pers ON fait_personne (personne_id, attribut);

CREATE INDEX message_canal ON message (canal_id, recu_le);

CREATE INDEX message_statut_i ON message (statut);

CREATE INDEX message_conv ON message (ref_conversation);

CREATE INDEX message_emetteur_i ON message (emetteur);

CREATE INDEX message_reporte ON message (reveil_reporte_info) WHERE reveil_reporte_info IS NOT NULL;

CREATE INDEX note_objet ON note (objet_table, objet_id);

CREATE INDEX historique_l ON historique (table_nom, ligne_id);

CREATE INDEX style_titulaire_personne ON "style_titulaire" (personne_id);

CREATE INDEX style_titulaire_en_cours ON "style_titulaire" (valide_au);

CREATE UNIQUE INDEX style_titulaire_perimetre ON "style_titulaire" (
  COALESCE(personne_id,0), COALESCE(groupe_id,0), COALESCE(canal_type,''), COALESCE(canal_id,0),
  COALESCE(sujet_id,0), statut) WHERE valide_au IS NULL AND statut IN ('valide','propose');

CREATE INDEX reunion_decision_cle ON reunion_decision (cle, valide_au);

CREATE INDEX reunion_decision_evt ON reunion_decision (evenement_id);

CREATE INDEX message_reaction_m ON message_reaction (message_id);

CREATE INDEX envoi_ref ON envoi (ref_message);

CREATE INDEX lien_objet ON lien (objet_table, objet_id);

CREATE INDEX lien_valeur ON lien (systeme, valeur);

CREATE INDEX compte_espace ON compte (espace_id);

CREATE INDEX identite_val ON identite (systeme, type, valeur);

CREATE INDEX canal_compte ON canal (compte_id);

CREATE INDEX canal_espace ON canal (espace_id);

CREATE INDEX evenement_canal ON evenement (canal_id);

CREATE INDEX evenement_espace ON evenement (espace_id);

CREATE VIEW v_index AS
  SELECT p.id AS personne_id, p.slug, p.nom, p.categorie,
    (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction,
    (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation,
    (SELECT niveau FROM confiance c WHERE c.personne_id=p.id AND c.valide_au IS NULL) AS confiance,
    (SELECT COUNT(*) FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id
       WHERE dp.personne_id=p.id AND d.etat NOT IN ('clos','abandonne')) AS dossiers_ouverts,
    (SELECT COUNT(*) FROM message m WHERE m.auteur_personne_id=p.id AND m.statut='a_repondre') AS a_repondre,
    (SELECT le FROM v_derniere_interaction v WHERE v.personne_id=p.id) AS derniere_interaction
  FROM personne p WHERE p.archive_le IS NULL;

CREATE VIEW v_registre AS
  SELECT pr.id AS proposition_id, pr.cree_le, pr.message_id, pr.canal_id, pr.destinataires,
    pr.jugement_auto, pr.jugement_raison, pr.action, pr.envoi_calcule,
    r.reponse, r.verdict, r.remarque, r.parole_id AS parole_reponse,
    m.auteur_personne_id AS personne_id, m.sujet_id AS sujet_id
  FROM proposition pr
  LEFT JOIN "reponse_titulaire" r ON r.proposition_id = pr.id
  LEFT JOIN message m ON m.id = pr.message_id;

CREATE VIEW v_candidats AS   -- Q3 : les chiffres, sans règle fixe ; la suggestion relève de l'agent
  SELECT canal_id, personne_id, sujet_id,
    COUNT(*) AS propositions,
    SUM(reponse='valide_tel_quel') AS validees_telles_quelles,
    SUM(reponse='corrige') AS corrigees,
    SUM(reponse='refuse') AS refusees,
    SUM(verdict='juste') AS justes,
    SUM(verdict IN ('a_tort_prudent','a_tort_audacieux')) AS a_tort,
    MAX(cree_le) AS derniere
  FROM v_registre WHERE reponse IS NOT NULL GROUP BY canal_id, personne_id, sujet_id;

CREATE VIEW v_a_reevaluer AS
  SELECT p.id AS personne_id, p.slug, c.niveau, c.valide_du,
    (SELECT le FROM v_derniere_interaction v WHERE v.personne_id=p.id) AS derniere_interaction
  FROM personne p JOIN confiance c ON c.personne_id=p.id AND c.valide_au IS NULL
  WHERE c.niveau='a_qualifier' AND p.archive_le IS NULL;

CREATE VIEW v_matrice AS
  SELECT rm.*, m.titre AS mandat_titre, m.etat AS mandat_etat, m.parole_id AS mandat_parole_id
  FROM regle_mode rm LEFT JOIN mandat m ON m.id = rm.mandat_id
  WHERE rm.mandat_id IS NULL OR m.etat = 'actif';

CREATE VIEW v_derniere_interaction AS
  SELECT personne_id, MAX(le) AS le FROM (
    SELECT personne_id, le FROM journal WHERE personne_id IS NOT NULL AND type='interaction'
    UNION ALL SELECT jp.personne_id, j.le FROM journal_personne jp JOIN journal j ON j.id=jp.journal_id
    UNION ALL SELECT auteur_personne_id, recu_le FROM message
      WHERE auteur_personne_id IS NOT NULL AND COALESCE(emetteur,'') NOT IN ('assistant','assistant_presume')
  ) GROUP BY personne_id;

CREATE TRIGGER message_ai AFTER INSERT ON message BEGIN
  INSERT INTO message_fts (rowid, objet, corps_texte) VALUES (new.id, new.objet, new.corps_texte);
END;

CREATE TRIGGER message_au AFTER UPDATE OF objet, corps_texte ON message BEGIN
  INSERT INTO message_fts (message_fts, rowid, objet, corps_texte) VALUES ('delete', old.id, old.objet, old.corps_texte);
  INSERT INTO message_fts (rowid, objet, corps_texte) VALUES (new.id, new.objet, new.corps_texte);
END;
`
