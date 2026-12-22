// Migration 51 (#834): replies that commit the owner no longer count toward mandate suggestions. The view of the
// candidates is replaced so that every reader of the candidate figures splits the as-is approvals the same way:
// non-committing when the pre-flight of the send declared no commitment, committing when one declared it, neither when
// the proposal was never sent through a pre-flight (no evidence).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

func init() { registerMigration(51, execScript(sqlMigrationCandidateCommitments)) }

const sqlMigrationCandidateCommitments = `
DROP VIEW IF EXISTS v_candidats;
CREATE VIEW v_candidats AS
  SELECT r.canal_id, r.personne_id, r.sujet_id,
    COUNT(*) AS propositions,
    SUM(r.reponse='valide_tel_quel') AS validees_telles_quelles,
    SUM(r.reponse='valide_tel_quel' AND COALESCE(c.engage, -1)=0) AS validees_sans_engagement,
    SUM(r.reponse='valide_tel_quel' AND COALESCE(c.engage, -1)=1) AS validees_engageantes,
    SUM(r.reponse='corrige') AS corrigees,
    SUM(r.reponse='refuse') AS refusees,
    SUM(r.verdict='juste') AS justes,
    SUM(r.verdict='a_tort_audacieux') AS a_tort,
    MAX(r.cree_le) AS derniere
  FROM v_registre r
  LEFT JOIN (SELECT e.proposition_id, MAX(p.engagement='oui') AS engage
      FROM envoi e JOIN preflight p ON p.envoi_id=e.id
      WHERE e.proposition_id IS NOT NULL GROUP BY e.proposition_id) c ON c.proposition_id=r.proposition_id
  WHERE r.reponse IS NOT NULL GROUP BY r.canal_id, r.personne_id, r.sujet_id;
`
