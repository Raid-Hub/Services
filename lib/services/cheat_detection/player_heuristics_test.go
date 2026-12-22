package cheat_detection

import "testing"

func playerWith(seconds int, c Character) Player {
	c.TimePlayedSeconds = seconds
	return Player{MembershipId: 1, Finished: true, TimePlayedSeconds: seconds, Characters: []Character{c}}
}

func TestKillsCheatProbabilityIgnoresPlayersWithUnderAMinutePlayed(t *testing.T) {
	p := playerWith(59, Character{Kills: 5000, GrenadeKills: 4000})

	prb, bits, _ := p.killsCheatProbability(5000, 59)

	if prb != 0 || bits != 0 {
		t.Fatalf("got (%v, %b), want a player under 60s to be unflaggable", prb, bits)
	}
}

func TestKillsCheatProbabilityNeedsTwoSignalsToFlagAPlayer(t *testing.T) {
	// 2000 kills in ten minutes alone is extreme but only one signal; adding an implausible
	// grenade rate makes it two. A single noisy metric must not flag a legitimate player.
	one := playerWith(600, Character{Kills: 2000})
	two := playerWith(600, Character{Kills: 2000, GrenadeKills: 1500})

	oneProb, _, _ := one.killsCheatProbability(8000, 2400)
	twoProb, twoBits, _ := two.killsCheatProbability(8000, 2400)

	if oneProb > PlayerThreshold {
		t.Fatalf("single-signal probability = %v, want <= %v", oneProb, PlayerThreshold)
	}
	if twoProb <= Threshold || !hasBits(twoBits, PlayerTotalKills|PlayerGrenadeKills) {
		t.Fatalf("two-signal probability = %v bits = %b, want flagged for kills and grenades", twoProb, twoBits)
	}
}

func TestKillsCheatProbabilityScalesDownShortAppearances(t *testing.T) {
	long := playerWith(600, Character{Kills: 2000, GrenadeKills: 1500})
	short := playerWith(75, Character{Kills: 250, GrenadeKills: 187})

	longProb, _, _ := long.killsCheatProbability(8000, 2400)
	shortProb, _, _ := short.killsCheatProbability(8000, 2400)

	if shortProb >= longProb {
		t.Fatalf("75s appearance probability = %v, want below the 10 minute appearance %v", shortProb, longProb)
	}
}

func TestWeaponDiversityDoesNotJudgeLowKillCounts(t *testing.T) {
	p := playerWith(3600, Character{Kills: 100, Weapons: []Weapon{{Kills: 100}}})

	if got := p.weaponDiversity(); got != 100 {
		t.Fatalf("diversity = %v, want the neutral score 100 under 150 weapon kills", got)
	}
}

func TestWeaponDiversityPenalisesOneWeaponRuns(t *testing.T) {
	oneWeapon := playerWith(1200, Character{Kills: 1000, Weapons: []Weapon{{Kills: 1000}}})
	varied := playerWith(1200, Character{Kills: 1000, Weapons: []Weapon{
		{Kills: 200}, {Kills: 180}, {Kills: 220}, {Kills: 190}, {Kills: 210},
	}})

	if one, many := oneWeapon.weaponDiversity(), varied.weaponDiversity(); one >= many {
		t.Fatalf("one-weapon score = %v, want below the varied loadout score %v", one, many)
	}
}

func TestHeavyAmmoCheatNeedsHeavyDominatedKills(t *testing.T) {
	heavy := playerWith(600, Character{Kills: 400, Weapons: []Weapon{{Kills: 400, AmmoType: "Heavy"}}})
	primary := playerWith(600, Character{Kills: 400, Weapons: []Weapon{{Kills: 400, AmmoType: "Primary"}}})

	if h, p := heavy.heavyAmmoCheat(), primary.heavyAmmoCheat(); h <= PlayerThreshold || p > PlayerThreshold {
		t.Fatalf("heavy = %v primary = %v, want only the heavy-dominated player above %v", h, p, PlayerThreshold)
	}
}
