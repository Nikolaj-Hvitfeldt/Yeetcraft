package testdb

// Fixed seeded entity identifiers for deterministic test data.
const (
	SeasonID   = "eeee0001-0000-4000-8000-000000000001"
	SeasonName = "E2E Test Season"

	// Seeded season bounds [SeasonStartsAt, SeasonEndsAt) for ingest season resolution.
	SeasonStartsAt = "2025-01-01T00:00:00Z"
	SeasonEndsAt   = "2026-01-01T00:00:00Z"

	PlayerSebID      = "eeee0002-0000-4000-8000-000000000001"
	PlayerMartinID   = "eeee0002-0000-4000-8000-000000000002"
	PlayerNiklasID   = "eeee0002-0000-4000-8000-000000000003"
	PlayerNikoID     = "eeee0002-0000-4000-8000-000000000004"
	PlayerSebName    = "Seb"
	PlayerMartinName = "Martin"
	PlayerNiklasName = "Niklas"
	PlayerNikoName   = "Niko"

	DungeonAlphaID             = "eeee0003-0000-4000-8000-000000000001"
	DungeonBetaID              = "eeee0003-0000-4000-8000-000000000002"
	DungeonAlphaName           = "Test Dungeon Alpha"
	DungeonBetaName            = "Test Dungeon Beta"
	DungeonAlphaChallengeMapID = 9001
	DungeonBetaChallengeMapID  = 9002
)

// SeededCharacter is one deterministic characters row in testdb seed data.
type SeededCharacter struct {
	ID           string
	PlayerID     string
	Name         string
	ClassKey     string
	DisplayOrder int
	GUID         string
}

// SeededCharacters is the authoritative character fixture for verify.
var SeededCharacters = []SeededCharacter{
	{ID: "eeee0004-0000-4000-8000-000000000001", PlayerID: PlayerSebID, Name: "Testchar A1", ClassKey: "warlock", DisplayOrder: 0, GUID: "Player-9999-00000001"},
	{ID: "eeee0004-0000-4000-8000-000000000002", PlayerID: PlayerSebID, Name: "Testchar A2", ClassKey: "priest", DisplayOrder: 1, GUID: "Player-9999-00000002"},
	{ID: "eeee0004-0000-4000-8000-000000000003", PlayerID: PlayerMartinID, Name: "Testchar B1", ClassKey: "priest", DisplayOrder: 0, GUID: "Player-9999-00000003"},
	{ID: "eeee0004-0000-4000-8000-000000000004", PlayerID: PlayerMartinID, Name: "Testchar B2", ClassKey: "shaman", DisplayOrder: 1, GUID: "Player-9999-00000004"},
	{ID: "eeee0004-0000-4000-8000-000000000005", PlayerID: PlayerNiklasID, Name: "Testchar C1", ClassKey: "hunter", DisplayOrder: 0, GUID: "Player-9999-00000005"},
	{ID: "eeee0004-0000-4000-8000-000000000006", PlayerID: PlayerNikoID, Name: "Testchar D1", ClassKey: "demonhunter", DisplayOrder: 0, GUID: "Player-9999-00000006"},
	{ID: "eeee0004-0000-4000-8000-000000000007", PlayerID: PlayerNikoID, Name: "Testchar D2", ClassKey: "evoker", DisplayOrder: 1, GUID: "Player-9999-00000007"},
}

// StatBaseline is one seeded cell at the known baseline (legacy_import ledger rows).
type StatBaseline struct {
	PlayerID  string
	DungeonID string
	Deaths    int
	Yeets     int
}

// BaselineStats is the authoritative mutable stats baseline for verify and reset.
var BaselineStats = []StatBaseline{
	{PlayerID: PlayerSebID, DungeonID: DungeonAlphaID, Deaths: 3, Yeets: 1},
	{PlayerID: PlayerSebID, DungeonID: DungeonBetaID, Deaths: 0, Yeets: 2},
	{PlayerID: PlayerMartinID, DungeonID: DungeonAlphaID, Deaths: 1, Yeets: 0},
	{PlayerID: PlayerMartinID, DungeonID: DungeonBetaID, Deaths: 2, Yeets: 3},
	{PlayerID: PlayerNiklasID, DungeonID: DungeonAlphaID, Deaths: 5, Yeets: 0},
	{PlayerID: PlayerNiklasID, DungeonID: DungeonBetaID, Deaths: 0, Yeets: 1},
	{PlayerID: PlayerNikoID, DungeonID: DungeonAlphaID, Deaths: 0, Yeets: 0},
	{PlayerID: PlayerNikoID, DungeonID: DungeonBetaID, Deaths: 1, Yeets: 1},
}

var seededPlayers = []struct {
	ID          string
	DisplayName string
}{
	{PlayerSebID, PlayerSebName},
	{PlayerMartinID, PlayerMartinName},
	{PlayerNiklasID, PlayerNiklasName},
	{PlayerNikoID, PlayerNikoName},
}

var seededDungeons = []struct {
	ID             string
	Name           string
	ChallengeMapID int
}{
	{DungeonAlphaID, DungeonAlphaName, DungeonAlphaChallengeMapID},
	{DungeonBetaID, DungeonBetaName, DungeonBetaChallengeMapID},
}

// SeededEncounter is one synthetic encounters catalog row (Phase 7).
type SeededEncounter struct {
	DungeonID          string
	JournalEncounterID int
	Name               string
	DisplayOrder       int
}

// Synthetic journal encounter ids and cause names from seed.sql.
const (
	EncounterAlphaOneID = 90011
	EncounterAlphaTwoID = 90012
	EncounterBetaOneID  = 90021
	SeededSpellID       = 1234
	SeededSpellName     = "Test Searing Bolt"
	SeededCreatureID    = 165251
	SeededCreatureName  = "Test Gargoyle"
)

// SeededEncounters is the authoritative encounter catalog fixture for verify.
var SeededEncounters = []SeededEncounter{
	{DungeonID: DungeonAlphaID, JournalEncounterID: EncounterAlphaOneID, Name: "Test Boss Alpha One", DisplayOrder: 1},
	{DungeonID: DungeonAlphaID, JournalEncounterID: EncounterAlphaTwoID, Name: "Test Boss Alpha Two", DisplayOrder: 2},
	{DungeonID: DungeonBetaID, JournalEncounterID: EncounterBetaOneID, Name: "Test Boss Beta One", DisplayOrder: 1},
}
