package core

import "strings"

func RecipientLabel(name, address string) string {
	switch {
	case address == "":
		return name
	case name == "" || strings.EqualFold(name, address):
		return address
	}
	return name + " <" + address + ">"
}
