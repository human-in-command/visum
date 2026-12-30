package core

func routingFirstText(first, second any) *string {
	if text := routingTextOf(first); text != nil {
		return text
	}
	return routingTextOf(second)
}

func routingMatchKindOf(obj map[string]any) string {
	text := routingFirstText(obj["match_kind"], obj["kind"])
	if text == nil || !containsString(RoutingMatchKinds, *text) {
		return RoutingMatchHandles
	}
	return *text
}

func routingMachinesOf(value any) []ExternalMachine {
	machines := []ExternalMachine{}
	list, ok := value.([]any)
	if !ok {
		return machines
	}
	for _, entry := range list {
		switch machine := entry.(type) {
		case map[string]any:
			if label := routingFirstText(machine["machine"], machine["name"]); label != nil {
				machines = append(machines, ExternalMachine{Machine: *label, Online: routingBoolOf(machine["online"])})
			}
		case string:
			if text := routingTextOf(machine); text != nil {
				machines = append(machines, ExternalMachine{Machine: *text})
			}
		}
	}
	return machines
}

func routingScoreOf(value any) float64 {
	switch score := value.(type) {
	case float64:
		return score
	case int64:
		return float64(score)
	}
	return 0.0
}

func routingReferredByOf(value any) []string {
	referredBy := []string{}
	list, ok := value.([]any)
	if !ok {
		return referredBy
	}
	for _, entry := range list {
		if text := routingTextOf(entry); text != nil {
			referredBy = append(referredBy, *text)
		}
	}
	return referredBy
}

func routingPresencesOf(value any) []ExternalPresence {
	presences := []ExternalPresence{}
	list, ok := value.([]any)
	if !ok {
		return presences
	}
	for _, entry := range list {
		presence, ok := entry.(map[string]any)
		if !ok || presence["archived_at"] != nil {
			continue
		}
		machine := routingTextOf(presence["machine"])
		if machine == nil {
			continue
		}
		online := routingBoolOf(presence["machine_online"])
		if online == nil {
			online = routingBoolOf(presence["online"])
		}
		presences = append(presences, ExternalPresence{Machine: *machine, Path: routingTextOf(presence["path"]), Online: online})
	}
	return presences
}

func routingAgentsOf(obj map[string]any) []ExternalProjectAgent {
	agents := []ExternalProjectAgent{}
	list, ok := obj["active_agents"].([]any)
	if !ok {
		list, _ = obj["agents"].([]any)
	}
	for _, entry := range list {
		agent, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		handle := routingTextOf(agent["handle"])
		if handle == nil {
			continue
		}
		agents = append(agents, ExternalProjectAgent{
			Address: *handle, Name: routingTextOf(agent["name"]),
			Type: routingTextOf(agent["agent_type"]), Machine: routingTextOf(agent["machine"]),
		})
	}
	return agents
}
