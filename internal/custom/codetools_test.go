package custom

import "testing"

func TestTheFloorsWordOnTheCodeToolsBeatsTheMachines(t *testing.T) {
	machine, floor := t.TempDir(), t.TempDir()
	if !CodeToolsOn(machine, floor) {
		t.Fatal("off with nothing said")
	}
	if err := SetCodeTools(machine, "off"); err != nil {
		t.Fatal(err)
	}
	if CodeToolsOn(machine, floor) || CodeTools(machine) != "off" || Scope(machine).CodeTools != "off" {
		t.Fatal("the machine's off didn't count")
	}
	if err := SetCodeTools(floor, "on"); err != nil {
		t.Fatal(err)
	}
	if !CodeToolsOn(machine, floor) {
		t.Fatal("the floor's on didn't beat the machine's off")
	}
	if err := SetCodeTools(floor, ""); err != nil || CodeTools(floor) != "" || CodeToolsOn(machine, floor) {
		t.Fatal("taking the floor's word away didn't go back to the machine's")
	}
	if SetCodeTools(floor, "maybe") == nil {
		t.Fatal("took maybe")
	}
}
