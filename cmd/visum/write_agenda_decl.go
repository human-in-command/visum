// Option and verb declarations for the native calendar write commands (`agenda reply`, `agenda create`,
// `agenda meeting`, `agenda modify`, `agenda delete`, `agenda block remove`) matching `assistant/services_agenda.py`.
package main

import "github.com/human-in-command/visum/internal/core"

func agendaWriteCommonOpts() []optDecl {
	return []optDecl{
		{flag: "--preflight", dest: "preflight", kind: optText},
		{flag: "--approval", dest: "parole", kind: optText}, //nolint:misspell // internal dest name
		{flag: "--dry-run", dest: "simuler", kind: optFlag}, //nolint:misspell // internal dest name
	}
}

func agendaBlockFieldOpts() []optDecl {
	return []optDecl{
		{flag: "--topic", dest: "sujet", kind: optText},                                            //nolint:misspell // internal dest name
		{flag: "--start", dest: "debut", kind: optText},                                            //nolint:misspell // internal dest name
		{flag: "--end", dest: "fin", kind: optText},                                                //nolint:misspell // internal dest name
		{flag: "--body", dest: "corps", kind: optText},                                             //nolint:misspell // internal dest name
		{flag: "--location", dest: "lieu", kind: optText},                                          //nolint:misspell // internal dest name
		{flag: "--shown-as", dest: "montre_comme", kind: optChoice, choices: core.CalendarShownAs}, //nolint:misspell // internal dest name
		{flag: "--private", dest: "prive", kind: optFlag},                                          //nolint:misspell // internal dest name
		{flag: "--day", dest: "journee", kind: optText},                                            //nolint:misspell // internal dest name
		{flag: "--agenda", dest: "agenda", kind: optText},
	}
}

func agendaMeetingFieldOpts() []optDecl {
	return []optDecl{
		{flag: "--topic", dest: "sujet", kind: optText},                                            //nolint:misspell // internal dest name
		{flag: "--start", dest: "debut", kind: optText},                                            //nolint:misspell // internal dest name
		{flag: "--end", dest: "fin", kind: optText},                                                //nolint:misspell // internal dest name
		{flag: "--body", dest: "corps", kind: optText},                                             //nolint:misspell // internal dest name
		{flag: "--location", dest: "lieu", kind: optText},                                          //nolint:misspell // internal dest name
		{flag: "--shown-as", dest: "montre_comme", kind: optChoice, choices: core.CalendarShownAs}, //nolint:misspell // internal dest name
		{flag: "--agenda", dest: "agenda", kind: optText},
		{flag: "--invitee", dest: "invite", kind: optAppendText},      //nolint:misspell // internal dest name
		{flag: "--optional", dest: "facultatif", kind: optAppendText}, //nolint:misspell // internal dest name
		{flag: "--no-teams", dest: "sans_teams", kind: optFlag},       //nolint:misspell // internal dest name
	}
}

func agendaFilterOpts() []optDecl {
	return []optDecl{
		{flag: "--space", dest: "espace", kind: optText},                                                     //nolint:misspell // internal dest name
		{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}}, //nolint:misspell // internal dest name and stored categories shared with Python
		{flag: "--account", dest: "compte", kind: optText},                                                   //nolint:misspell // internal dest name
		{flag: "--tool", dest: "outil", kind: optText},                                                       //nolint:misspell // internal dest name
		{flag: "--connector", dest: "connecteur", kind: optText},                                             //nolint:misspell // internal dest name
	}
}

func agendaReplyDecl() verbDecl {
	opts := []optDecl{
		{flag: "--answer", dest: "reponse", kind: optChoice, choices: core.CalendarAnswers, required: true}, //nolint:misspell // internal dest name
		{flag: "--comment", dest: "commentaire", kind: optText},                                             //nolint:misspell // internal dest name
		{flag: "--no-reply-send", dest: "sans_envoyer_reponse", kind: optFlag},                              //nolint:misspell // internal dest name
	}
	opts = append(opts, agendaWriteCommonOpts()...)
	return verbDecl{
		internal: "agenda repondre",                                                                       //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: opts, positionals: []posDecl{{name: "evenement", required: true}}}, //nolint:misspell // internal dest name
		native:   agendaReplyVerb,
	}
}

func agendaCreateDecl() verbDecl {
	opts := append(agendaBlockFieldOpts(), agendaFilterOpts()...)
	opts = append(opts, agendaWriteCommonOpts()...)
	return verbDecl{
		internal: "agenda creer", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: opts},
		native:   agendaCreateVerb,
	}
}

func agendaMeetingDecl() verbDecl {
	opts := append(agendaMeetingFieldOpts(), agendaFilterOpts()...)
	opts = append(opts, agendaWriteCommonOpts()...)
	return verbDecl{
		internal: "agenda reunion", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: opts},
		native:   agendaMeetingVerb,
	}
}

func agendaModifyDecl() verbDecl {
	opts := append(agendaBlockFieldOpts(), agendaWriteCommonOpts()...)
	return verbDecl{
		internal: "agenda modifier",                                                                       //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: opts, positionals: []posDecl{{name: "evenement", required: true}}}, //nolint:misspell // internal dest name
		native:   agendaModifyVerb,
	}
}

func agendaDeleteDecl() verbDecl {
	return verbDecl{
		internal: "agenda supprimer",                                                                                         //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: agendaWriteCommonOpts(), positionals: []posDecl{{name: "evenement", required: true}}}, //nolint:misspell // internal dest name
		native:   agendaDeleteVerb,
	}
}

func agendaBlockRemoveDecl() verbDecl {
	return verbDecl{
		internal: "agenda bloc retirer", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: agendaWriteCommonOpts(), positionals: []posDecl{{name: "bloc", required: true}}},
		native:   agendaBlockRemoveVerb,
	}
}
