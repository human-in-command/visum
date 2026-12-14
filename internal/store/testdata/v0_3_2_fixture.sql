-- A synthetic database as Visum 0.3.2 left it, loaded on top of its schema (user_version 1): every data migration
-- of the chain finds rows to move. Fictitious names and example.com addresses only.
INSERT INTO espace (id, cree_le, slug, nom, categorie) VALUES (1, '2025-01-01T08:00:00Z', 'work', 'Work', 'pro');
INSERT INTO compte (id, cree_le, slug, espace_id, provider, identifiant, actif) VALUES
  (1, '2025-01-01T08:00:00Z', 'acct-a', 1, 'm365', 'owner@example.com', 1),
  (2, '2025-01-01T08:00:00Z', 'acct-b', 1, 'gmail', 'owner@example.org', 1),
  (3, '2025-01-01T08:00:00Z', 'acct-old', 1, 'imap', 'old@example.net', 0);
INSERT INTO personne (id, cree_le, slug, nom, est_titulaire) VALUES
  (1, '2025-01-01T08:00:00Z', 'owner', 'Owner Example', 1),
  (2, '2025-01-01T08:00:00Z', 'erin-example', 'Erin Example', 0),
  (3, '2025-01-01T08:00:00Z', 'bob-example', 'Bob Example', 0),
  (4, '2025-01-01T08:00:00Z', 'carol-example', 'Carol Example', 0);
INSERT INTO parole (id, cree_le, canal_fil, canal_msg, auteur, dite_le, citation, statut_verif) VALUES
  (1, '2025-01-04T09:00:00Z', 10, 20, 'owner', '2025-01-04T09:00:00Z', 'Use the formal register', 'verifiee');
INSERT INTO sujet (id, cree_le, slug, libelle, perimetre) VALUES (1, '2025-01-01T08:00:00Z', 'budget', 'Budget', 'assistant');
INSERT INTO canal (id, cree_le, systeme, type, ref_externe, titre, compte_id, espace_id) VALUES
  (1, '2025-01-01T08:00:00Z', 'm365', 'conversation_mail', 'conv-1', 'Budget', 1, 1),
  (2, '2025-01-01T08:00:00Z', 'gmail', 'conversation_mail', 'conv-2', 'Travel', 2, 1),
  (3, '2025-01-01T08:00:00Z', 'm365', 'chat_groupe', 'chat-1', 'Team', 1, 1),
  (4, '2025-01-01T08:00:00Z', 'm365', 'chat_1a1', 'chat-2', NULL, NULL, 1);
INSERT INTO message (id, cree_le, canal_id, ref_message, auteur_personne_id, auteur_nom, auteur_mail, recu_le, objet,
                     corps_texte, statut, emetteur) VALUES
  (1, '2025-01-02T08:00:00Z', 1, 'msg-1', 2, 'Erin Example', ' Erin@Example.com ', '2025-01-02T08:00:00Z',
   'Quarterly budget', 'Please review the quarterly budget before Friday.', 'a_repondre', 'autrui'),
  (2, '2025-01-02T09:00:00Z', 2, 'msg-2', 3, 'Bob Example', 'bob@example.com', '2025-01-02T09:00:00Z',
   'Travel plans', 'The train leaves at nine.', 'a_lire', 'autrui'),
  (3, '2025-01-02T10:00:00Z', 1, 'msg-3', 3, 'Bob Example', 'bob@example.com', '2025-01-02T10:00:00Z',
   'Re: Quarterly budget', 'Numbers attached.', 'nouveau', 'autrui'),
  (4, '2025-01-02T11:00:00Z', 3, 'msg-4', 4, 'Carol Example', NULL, '2025-01-02T11:00:00Z',
   NULL, 'Standup moved to ten.', 'nouveau', 'autrui'),
  (5, '2025-01-02T12:00:00Z', 4, 'msg-5', 2, 'Erin Example', NULL, '2025-01-02T12:00:00Z',
   NULL, 'Lunch today?', 'nouveau', 'autrui');
INSERT INTO message_destinataire (id, cree_le, message_id, personne_id, nom, mail, role) VALUES
  (1, '2025-01-02T08:00:00Z', 1, 4, 'Carol Example', 'carol@example.com', 'to');
INSERT INTO canal_membre (id, cree_le, canal_id, personne_id, mail, nom) VALUES
  (1, '2025-01-01T08:00:00Z', 3, 4, NULL, 'Carol Example');
INSERT INTO identite (id, cree_le, personne_id, systeme, type, valeur, valide_du) VALUES
  (1, '2025-01-01T08:00:00Z', 2, 'legacy', 'mail', 'erin@example.com', '2025-01-01T08:00:00Z'),
  (2, '2025-01-01T08:00:00Z', 3, 'm365', 'mail', 'bob@example.com', '2025-01-01T08:00:00Z'),
  (3, '2025-01-01T08:00:00Z', 4, 'm365', 'compte_id', 'acc-carol', '2025-01-01T08:00:00Z'),
  (4, '2025-01-01T08:00:00Z', 2, 'm365', 'compte_id', 'acc-erin', '2025-01-01T08:00:00Z'),
  (5, '2025-01-01T08:00:00Z', 4, 'm365', 'mail', 'carol@example.com', '2025-01-01T08:00:00Z');
INSERT INTO curseur (id, cree_le, systeme, cle, valeur, compte_id) VALUES
  (1, '2025-01-01T08:00:00Z', 'm365', 'delta', 'legacy-token', 0),
  (2, '2025-01-01T08:00:00Z', 'm365', 'delta', 'account-token', 1),
  (3, '2025-01-01T08:00:00Z', 'gmail', 'sync', 'legacy-history', 0),
  (4, '2025-01-01T08:00:00Z', 'gmail', 'sync', 'inactive-history', 3),
  (5, '2025-01-01T08:00:00Z', 'imap', 'uid', 'legacy-uid', 0);
INSERT INTO regle_urgence (id, cree_le, type, personne_id, motif, effet, parole_id, valide_du, valide_au) VALUES
  (1, '2025-01-01T08:00:00Z', 'personne', 2, 'erin-example', 'reveil_immediat', 1, '2025-01-01T08:00:00Z', NULL),
  (2, '2025-01-01T08:00:00Z', 'mot', NULL, 'budget', 'point_suivant', NULL, '2025-01-01T08:00:00Z', NULL),
  (3, '2025-01-01T08:00:00Z', 'changement', NULL, 'Agenda annulé', 'reveil_immediat', NULL, '2025-01-01T08:00:00Z', NULL),
  (4, '2025-01-01T08:00:00Z', 'changement', NULL, 'MODIFIÉ', 'ignorer', NULL, '2025-01-01T08:00:00Z', NULL),
  (5, '2025-01-01T09:30:00Z', 'changement', NULL, 'tout changement', 'point_suivant', NULL, '', NULL),
  (6, '2025-01-01T08:00:00Z', 'mot', NULL, 'urgent', 'reveil_immediat', NULL, '2025-01-01T08:00:00Z',
   '2025-03-01T00:00:00Z');
INSERT INTO lien (id, cree_le, objet_table, objet_id, systeme, type, valeur, libelle) VALUES
  (1, '2025-01-01T08:00:00Z', 'personne', 2, 'relay', 'fil', '42', NULL),
  (2, '2025-01-01T08:00:00Z', 'personne', 2, 'bridge', 'fil', '42', 'thread 42'),
  (3, '2025-01-01T08:00:00Z', 'personne', 3, 'relay', 'msg', '43', NULL),
  (4, '2025-01-01T08:00:00Z', 'sujet', 1, 'old-tracker', 'ticket', 'BUD-1', NULL),
  (5, '2025-01-01T08:00:00Z', 'sujet', 1, 'mixed', 'fil', '7', NULL),
  (6, '2025-01-01T08:00:00Z', 'sujet', 1, 'mixed', 'ticket', 'BUD-2', NULL),
  (7, '2025-01-01T08:00:00Z', 'personne', 2, 'gmail', 'fil', '44', NULL),
  (8, '2025-01-01T08:00:00Z', 'sujet', 1, 'old-tracker', 'ticket', 'BUD-1', ' '),
  (9, '2025-01-01T08:00:00Z', 'sujet', 1, 'old-tracker', 'ticket', 'BUD-1', 'Budget issue');
INSERT INTO journal (id, cree_le, le, type, titre, personne_id, sujet_id) VALUES
  (1, '2025-01-03T08:00:00Z', '2025-01-03T08:00:00Z', 'lecon', 'Tone with Erin', 2, 1),
  (2, '2025-01-04T08:00:00Z', '2025-01-04T08:00:00Z', 'lecon', 'Register', NULL, NULL),
  (3, '2025-01-04T08:30:00Z', '2025-01-04T08:30:00Z', 'lecon', 'Topic only', NULL, 1);
INSERT INTO journal_personne (id, cree_le, journal_id, personne_id) VALUES
  (1, '2025-01-03T08:00:00Z', 1, 3),
  (2, '2025-01-04T08:00:00Z', 2, 4),
  (3, '2025-01-04T08:30:00Z', 3, 2),
  (4, '2025-01-04T08:30:00Z', 1, 2);
INSERT INTO decision (id, cree_le, texte, categorie, portee_table, portee_id, parole_id, ticket, dite_le, valide_du,
                      valide_au, remplace_id) VALUES
  (1, '2025-01-05T10:00:00Z', 'Answer Erin in French', 'relation', 'personne', 2, 1, 'T-1', '2025-01-05T09:00:00Z',
   '2025-01-05T10:00:00Z', NULL, NULL),
  (2, '2025-01-02T10:00:00Z', 'Old wording for the budget channel', 'conduite', 'canal', 1, NULL, NULL, NULL,
   '2025-01-02T10:00:00Z', '2025-01-05T10:00:00Z', NULL),
  (3, '2025-01-05T10:00:00Z', 'New wording for the budget channel', 'conduite', 'canal', 1, NULL, NULL, NULL,
   '2025-01-05T10:00:00Z', NULL, 2),
  (4, '2025-01-06T10:00:00Z', 'Scoped to someone no longer here', 'relation', 'personne', 77, NULL, NULL, NULL,
   '2025-01-06T10:00:00Z', NULL, NULL),
  (5, '2025-01-06T11:00:00Z', 'General conduct', 'conduite', NULL, NULL, NULL, NULL, NULL,
   '2025-01-06T11:00:00Z', NULL, NULL);
INSERT INTO lecon (id, cree_le, texte, categorie, journal_id, parole_id, statut, obsolete_le) VALUES
  (1, '2025-01-03T08:00:00Z', 'Keep mails to Erin short', 'ton', 1, NULL, 'active', NULL),
  (2, '2025-01-04T08:00:00Z', 'Use the formal register', 'ton', 2, 1, 'obsolete', '2025-02-01T00:00:00Z'),
  (3, '2025-02-01T00:00:00Z', 'Use the neutral register', 'ton', NULL, NULL, 'active', NULL),
  (4, '2025-01-04T08:30:00Z', 'Check the topic first', 'verification', 3, NULL, 'obsolete', NULL);
INSERT INTO historique (id, cree_le, table_nom, ligne_id, champ, avant, apres, par, le) VALUES
  (1, '2025-02-01T00:00:00Z', 'lecon', 2, 'obsolete', NULL, 'lecon:3', 'assistant', '2025-02-01T00:00:00Z');
INSERT INTO signal_apprentissage (id, cree_le, cle, famille, etat, maj_le) VALUES
  (1, '2025-01-07T08:00:00Z', 'style:erin', 'style', 'emis', '2025-01-07T08:00:00Z');
INSERT INTO reunion_decision (id, cree_le, cle, ical_uid, decision, source, valide_du) VALUES
  (1, '2025-01-08T08:00:00Z', 'meeting-1', 'ical-1', 'a_decider', 'assistant', '2025-01-08T08:00:00Z');
INSERT INTO reglage (id, cree_le, cle, valeur, maj_le) VALUES (1, '2025-01-01T08:00:00Z', 'phase', 'croisiere', '2025-01-01T08:00:00Z');
