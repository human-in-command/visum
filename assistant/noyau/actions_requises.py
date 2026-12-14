"""Required actions: the trailing block of `wakeup show` and `message qualify`. Pure: the order and the omission.

What still has to be done about the messages a command has just shown, in five keys, in this order: contacts still to
qualify, groups still to decide, attachments still to read, topics still to frame, repositories still to qualify. An
empty key is left out; when everything is empty the block itself is left out. Lower-urgency upkeep (an unvalidated
learned style, for instance) stays out of here on purpose: it belongs to `brief --today` only.
"""

CLES = ("to_qualify", "groups_to_decide", "unread_attachments", "topic_to_frame", "routing_to_qualify")


def assembler(to_qualify=(), groups_to_decide=(), unread_attachments=(), topic_to_frame=(), routing_to_qualify=()):
    """The block: the non-empty keys, in the order of `CLES`, or None when there is nothing to do."""
    valeurs = {"to_qualify": to_qualify, "groups_to_decide": groups_to_decide,
               "unread_attachments": unread_attachments, "topic_to_frame": topic_to_frame,
               "routing_to_qualify": routing_to_qualify}
    bloc = {}
    for cle in CLES:
        if valeurs[cle]:
            bloc[cle] = list(valeurs[cle])
    return bloc or None
