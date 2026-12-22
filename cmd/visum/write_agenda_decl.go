// Option and verb declarations for the native calendar write commands (`agenda reply`, `agenda create`,
// `agenda meeting`, `agenda modify`, `agenda delete`, `agenda block remove`) matching `assistant/services_agenda.py`.
package main

import "github.com/human-in-command/visum/internal/core"

func agendaWriteCommonOpts() []optDecl {
	return []optDecl{
		{flag: "--preflight", dest: "preflight", kind: optText, help: "arg.preflight"},
		{flag: "--approval", dest: "parole", kind: optText, help: "arg.parole"},  //nolint:misspell // internal dest name
		{flag: "--dry-run", dest: "simuler", kind: optFlag, help: "arg.simuler"}, //nolint:misspell // internal dest name
	}
}

func agendaBlockFieldOpts() []optDecl {
	return []optDecl{
		{flag: "--topic", dest: "sujet", kind: optText},                                            //nolint:misspell // internal dest name
		{flag: "--start", dest: "debut", kind: optText, help: "arg.debut"},                         //nolint:misspell // internal dest name
		{flag: "--end", dest: "fin", kind: optText},                                                //nolint:misspell // internal dest name
		{flag: "--body", dest: "corps", kind: optText, help: "arg.corps"},                          //nolint:misspell // internal dest name
		{flag: "--location", dest: "lieu", kind: optText},                                          //nolint:misspell // internal dest name
		{flag: "--shown-as", dest: "montre_comme", kind: optChoice, choices: core.CalendarShownAs}, //nolint:misspell // internal dest name
		{flag: "--private", dest: "prive", kind: optFlag, help: "arg.prive"},                       //nolint:misspell // internal dest name
		{flag: "--day", dest: "journee", kind: optText, help: "arg.journee"},                       //nolint:misspell // internal dest name
		{flag: "--agenda", dest: "agenda", kind: optText, help: "arg.agenda"},
	}
}

func agendaMeetingFieldOpts() []optDecl {
	return []optDecl{
		{flag: "--topic", dest: "sujet", kind: optText, help: "arg.agenda reunion.sujet"},                                               //nolint:misspell // internal dest name
		{flag: "--start", dest: "debut", kind: optText, help: "arg.debut"},                                                              //nolint:misspell // internal dest name
		{flag: "--end", dest: "fin", kind: optText, help: "arg.agenda meeting.end"},                                                     //nolint:misspell // internal dest name
		{flag: "--body", dest: "corps", kind: optText, help: "arg.agenda reunion.corps"},                                                //nolint:misspell // internal dest name
		{flag: "--location", dest: "lieu", kind: optText, help: "arg.agenda meeting.location"},                                          //nolint:misspell // internal dest name
		{flag: "--shown-as", dest: "montre_comme", kind: optChoice, choices: core.CalendarShownAs, help: "arg.agenda meeting.shown-as"}, //nolint:misspell // internal dest name
		{flag: "--agenda", dest: "agenda", kind: optText, help: "arg.agenda"},
		{flag: "--invitee", dest: "invite", kind: optAppendText, help: "arg.invite"},          //nolint:misspell // internal dest name
		{flag: "--optional", dest: "facultatif", kind: optAppendText, help: "arg.facultatif"}, //nolint:misspell // internal dest name
		{flag: "--no-teams", dest: "sans_teams", kind: optFlag, help: "arg.sans-teams"},       //nolint:misspell // internal dest name
	}
}

func agendaFilterOpts() []optDecl {
	return []optDecl{
		{flag: "--space", dest: "espace", kind: optText, help: "arg.espace"},                                                        //nolint:misspell // internal dest name
		{flag: "--category", dest: "categorie", kind: optChoice, choices: []string{"perso", "pro", "autre"}, help: "arg.categorie"}, //nolint:misspell // internal dest name and stored categories shared with Python
		{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},                                                      //nolint:misspell // internal dest name
		{flag: "--tool", dest: "outil", kind: optText, help: "arg.outil"},                                                           //nolint:misspell // internal dest name
		{flag: "--connector", dest: "connecteur", kind: optText, help: "arg.connecteur"},                                            //nolint:misspell // internal dest name
	}
}

func agendaReplyDecl() verbDecl {
	opts := []optDecl{
		{flag: "--answer", dest: "reponse", kind: optChoice, choices: core.CalendarAnswers, required: true, help: "arg.reponse"}, //nolint:misspell // internal dest name
		{flag: "--comment", dest: "commentaire", kind: optText, help: "arg.agenda reply.comment"},                                //nolint:misspell // internal dest name
		{flag: "--no-reply-send", dest: "sans_envoyer_reponse", kind: optFlag, help: "arg.sans-envoyer-reponse"},                 //nolint:misspell // internal dest name
	}
	opts = append(opts, agendaWriteCommonOpts()...)
	return verbDecl{
		internal: "agenda repondre",                                                                                                               //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: opts, positionals: []posDecl{{name: "evenement", required: true, public: "event", help: "arg.evenement"}}}, //nolint:misspell // internal dest name
		native:   agendaReplyVerb,
	}
}

func agendaCreateDecl() verbDecl {
	opts := append(withHelp(agendaBlockFieldOpts(), map[string]string{"--topic": "arg.agenda creer.sujet", "--end": "arg.agenda create.end",
		"--location": "arg.agenda create.location", "--shown-as": "arg.agenda create.shown-as"}), agendaFilterOpts()...)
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
	opts := append(withHelp(agendaBlockFieldOpts(), map[string]string{"--topic": "arg.agenda modifier.sujet", "--end": "arg.agenda modify.end",
		"--location": "arg.agenda modify.location", "--shown-as": "arg.agenda modify.shown-as"}), agendaWriteCommonOpts()...)
	return verbDecl{
		internal: "agenda modifier",                                                                                                               //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: opts, positionals: []posDecl{{name: "evenement", required: true, public: "event", help: "arg.evenement"}}}, //nolint:misspell // internal dest name
		native:   agendaModifyVerb,
	}
}

func agendaDeleteDecl() verbDecl {
	return verbDecl{
		internal: "agenda supprimer",                                                                                                                                 //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: agendaWriteCommonOpts(), positionals: []posDecl{{name: "evenement", required: true, public: "event", help: "arg.evenement"}}}, //nolint:misspell // internal dest name
		native:   agendaDeleteVerb,
	}
}

func agendaBlockRemoveDecl() verbDecl {
	return verbDecl{
		internal: "agenda bloc retirer", //nolint:misspell // internal command name, translated at the boundary
		decl:     commandDecl{options: agendaWriteCommonOpts(), positionals: []posDecl{{name: "bloc", required: true, public: "block", help: "arg.bloc"}}},
		native:   agendaBlockRemoveVerb,
	}
}
