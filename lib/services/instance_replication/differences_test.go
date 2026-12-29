package instance_replication

import (
	"raidhub/lib/dto"
	"testing"
	"time"
)

func storedRun(id int64, completed time.Time, weapons ...dto.InstanceCharacterWeapon) copiedRow {
	return newCopiedRow(Instance{Instance: dto.Instance{InstanceId: id, DateCompleted: completed, Players: []dto.InstancePlayer{
		{Player: dto.PlayerInfo{MembershipId: 1}, Characters: []dto.InstanceCharacter{{CharacterId: 5, Weapons: weapons}}},
		{Player: dto.PlayerInfo{MembershipId: 2}},
	}}}.columns())
}

var (
	rifle = dto.InstanceCharacterWeapon{WeaponHash: 10, Kills: 3}
	bow   = dto.InstanceCharacterWeapon{WeaponHash: 9, Kills: 1}
)

// Postgres returns weapons in any order. Treating that as a change would queue every run, every night.
func TestTheSameRunInAnotherOrderIsNotADifference(t *testing.T) {
	d := newDifferences([]copiedRow{storedRun(7, noon, rifle, bow)}, []copiedRow{storedRun(7, noon.In(time.FixedZone("", 3600)), bow, rifle)})
	if len(d.all()) != 0 {
		t.Fatalf("differences = %+v, want none", d)
	}
}

func TestDifferences(t *testing.T) {
	better := rifle
	better.Kills++
	d := newDifferences(
		[]copiedRow{storedRun(1, noon, rifle), storedRun(2, noon, rifle), storedRun(3, one, rifle)},
		[]copiedRow{storedRun(2, noon, better), storedRun(3, noon, rifle), storedRun(4, noon, rifle)},
	)

	if len(d.Changed) != 1 || d.Changed[0].InstanceId != 2 {
		t.Errorf("changed = %+v, want run 2, whose weapon kills differ", d.Changed)
	}
	if len(d.Missing) != 2 || d.Missing[0].InstanceId != 1 || d.Missing[1].InstanceId != 3 {
		t.Errorf("missing = %+v, want run 1 and run 3 at its new date", d.Missing)
	}
	extra := map[int64]bool{}
	for _, change := range d.Extra {
		if change.OldDateCompleted == nil || !change.OldDateCompleted.Equal(noon) {
			t.Errorf("extra run %d has old date %v; without the right one it cannot be removed", change.InstanceId, change.OldDateCompleted)
		}
		extra[change.InstanceId] = true
	}
	if len(extra) != 2 || !extra[3] || !extra[4] {
		t.Errorf("extra = %+v, want run 3 at its old date and the deleted run 4", d.Extra)
	}
}

// A run being copied during the first comparison is not a mismatch.
func TestOnlyDifferencesFoundTwiceCount(t *testing.T) {
	first := Differences{Missing: []Change{{InstanceId: 1}, {InstanceId: 2}}}
	second := Differences{Missing: []Change{{InstanceId: 2}}, Changed: []Change{{InstanceId: 3}}}
	if got := second.foundIn(first).all(); len(got) != 1 || got[0].InstanceId != 2 {
		t.Fatalf("confirmed = %+v, want only run 2", got)
	}
}
