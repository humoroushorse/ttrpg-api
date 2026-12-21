package characters

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// Group inventory (docs/vtt/lld-dnd.md, "Group inventory"): the party's stash and its coins, the quest items, and
// moves between the campaign's characters and the stash. Anyone in the campaign uses the stash; what a character
// carries is given away by whoever may change its inventory (its owner, its editors, the DMs). Pins, quest items
// and hiding who holds one are the DMs'. Every change is logged on the campaign and on each character it touched,
// and sent on the campaign's stream.

// stashEnd names the stash as a move's from or to; anything else is a character's id.
const stashEnd = "stash"

// What holds a quest item (QuestItem.HeldBy).
const (
	heldByStash     = "stash"
	heldByCharacter = "character"
	heldByHidden    = "hidden"
)

// StashItem is an item in the party's stash (StashItem in the API).
type StashItem struct {
	ID                 uuid.UUID  `json:"id"`
	ItemID             *uuid.UUID `json:"item_id"`
	ItemName           *string    `json:"item_name"`
	ItemSlug           *string    `json:"item_slug"`
	CustomName         *string    `json:"custom_name"`
	CustomDescription  *string    `json:"custom_description"`
	Quantity           int32      `json:"quantity"`
	Note               *string    `json:"note"`
	Category           *string    `json:"category"`
	Subcategory        *string    `json:"subcategory"`
	Rarity             *string    `json:"rarity"`
	RequiresAttunement bool       `json:"requires_attunement"`
	ChargesMax         *int       `json:"charges_max,omitempty"`
	ChargesUsed        int        `json:"charges_used"`
	Quest              bool       `json:"quest"`
	// the DMs'
	HolderHidden *bool `json:"holder_hidden,omitempty"`
}

// QuestItem is one of the party's quest items, the stash's or a character's, and who holds it.
type QuestItem struct {
	ID            uuid.UUID  `json:"id"`
	HeldBy        string     `json:"held_by"`
	CharacterID   *uuid.UUID `json:"character_id,omitempty"`
	CharacterName string     `json:"character_name,omitempty"`
	Name          string     `json:"name"`
	ItemSlug      *string    `json:"item_slug"`
	Rarity        *string    `json:"rarity"`
	Category      *string    `json:"category"`
	Subcategory   *string    `json:"subcategory"`
	Quantity      int32      `json:"quantity"`
	// the DMs'
	HolderHidden *bool `json:"holder_hidden,omitempty"`
}

type inventoryCharacter struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	OwnerUsername *string   `json:"owner_username,omitempty"`
	CanEdit       bool      `json:"can_edit"`
}

// CampaignInventory is GET /campaigns/{id}/inventory's answer, and every inventory write's.
type CampaignInventory struct {
	CampaignID uuid.UUID            `json:"campaign_id"`
	Currency   map[string]int       `json:"currency"`
	Items      []StashItem          `json:"items"`
	QuestItems []QuestItem          `json:"quest_items"`
	Characters []inventoryCharacter `json:"characters"`
	Viewer     struct {
		DM bool `json:"dm"`
	} `json:"viewer"`
}

// party is the caller in a campaign and the campaign's characters.
type party struct {
	campaignID uuid.UUID
	who        access.Campaign
	userID     uuid.UUID
	characters []db.CampaignCharactersRow
	// whose items and coins the caller may give away: theirs and their editors', every one for the DMs
	editable map[uuid.UUID]bool
}

func loadParty(ctx context.Context, q *db.Queries, campaignID, userID uuid.UUID) (party, error) {
	who, err := requireCampaign(ctx, q, campaignID, userID, access.UseStash)
	if err != nil {
		return party{}, err
	}
	rows, err := q.CampaignCharacters(ctx, campaignID)
	if err != nil {
		return party{}, err
	}
	p := party{campaignID: campaignID, who: who, userID: userID, characters: rows, editable: map[uuid.UUID]bool{}}
	if p.dm() {
		for _, c := range rows {
			p.editable[c.ID] = true
		}
		return p, nil
	}
	mine, err := q.EditableCampaignCharacters(ctx, db.EditableCampaignCharactersParams{CampaignID: campaignID, UserID: userID})
	if err != nil {
		return party{}, err
	}
	for _, id := range mine {
		p.editable[id] = true
	}
	return p, nil
}

func (p party) dm() bool { return p.who.Role == access.DM }

func (p party) character(id uuid.UUID) (db.CampaignCharactersRow, bool) {
	for _, c := range p.characters {
		if c.ID == id {
			return c, true
		}
	}
	return db.CampaignCharactersRow{}, false
}

// end is a move's from or to: the stash, or one of the campaign's characters.
type end struct {
	stash     bool
	character db.CampaignCharactersRow
}

func (p party) end(field, raw string) (end, error) {
	if raw == stashEnd {
		return end{stash: true}, nil
	}
	id, err := uuid.Parse(raw)
	if err == nil {
		if c, ok := p.character(id); ok {
			return end{character: c}, nil
		}
	}
	return end{}, httpx.Unprocessable("%s: stash, or the id of one of the campaign's characters", field)
}

func (e end) same(other end) bool {
	return e.stash == other.stash && (e.stash || e.character.ID == other.character.ID)
}

// mayGiveFrom: the stash is anyone's in the party; a character's things are given away by whoever may change them.
func (p party) mayGiveFrom(e end) error {
	if e.stash || p.editable[e.character.ID] {
		return nil
	}
	return httpx.Forbidden("only %s's owner, its editors and the campaign's DMs give away what it carries", e.character.Name)
}

func parseCurrency(raw []byte) map[string]int {
	out := map[string]int{}
	_ = json.Unmarshal(raw, &out)
	return out
}

// textCharges is how many charges an item's own text, else its catalog text, says it has.
func textCharges(custom *string, catalog string) (int, bool) {
	if custom != nil {
		if n, ok := tabletop.ItemCharges(tabletop.PlainText(*custom)); ok {
			return n, true
		}
	}
	return tabletop.ItemCharges(tabletop.PlainText(catalog))
}

func loadInventory(ctx context.Context, q *db.Queries, p party) (CampaignInventory, error) {
	out := CampaignInventory{CampaignID: p.campaignID, Items: []StashItem{}, QuestItems: []QuestItem{},
		Characters: []inventoryCharacter{}}
	out.Viewer.DM = p.dm()
	raw, err := q.CampaignCurrency(ctx, p.campaignID)
	if err != nil {
		return out, err
	}
	out.Currency = parseCurrency(raw)
	dmOnly := func(v bool) *bool {
		if !p.dm() {
			return nil
		}
		return &v
	}
	rows, err := q.StashItems(ctx, p.campaignID)
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		it := row.DndCampaignItem
		item := StashItem{ID: it.ID, ItemID: it.ItemID, ItemName: row.ItemName, ItemSlug: row.ItemSlug,
			CustomName: it.CustomName, CustomDescription: it.CustomDescription, Quantity: it.Quantity, Note: it.Note,
			Category: row.ItemCategory, Subcategory: row.ItemSubcategory, Rarity: row.ItemRarity,
			RequiresAttunement: row.RequiresAttunement, ChargesUsed: int(it.ChargesUsed), Quest: it.Quest,
			HolderHidden: dmOnly(it.HolderHidden)}
		if n, ok := textCharges(it.CustomDescription, row.ItemDescription); ok {
			item.ChargesMax, item.ChargesUsed = &n, min(item.ChargesUsed, n)
		}
		out.Items = append(out.Items, item)
		if it.Quest {
			out.QuestItems = append(out.QuestItems, QuestItem{ID: it.ID, HeldBy: heldByStash,
				Name: nameOr(it.CustomName, row.ItemName), ItemSlug: row.ItemSlug, Rarity: row.ItemRarity, Category: row.ItemCategory,
				Subcategory: row.ItemSubcategory, Quantity: it.Quantity, HolderHidden: dmOnly(it.HolderHidden)})
		}
	}
	carried, err := q.PartyQuestItems(ctx, p.campaignID)
	if err != nil {
		return out, err
	}
	for _, row := range carried {
		quest := QuestItem{ID: row.ID, HeldBy: heldByCharacter, Name: row.Name, ItemSlug: row.ItemSlug,
			Rarity: row.ItemRarity, Category: row.ItemCategory, Subcategory: row.ItemSubcategory, Quantity: row.Quantity,
			HolderHidden: dmOnly(row.HolderHidden)}
		if row.HolderHidden && !p.dm() && !p.editable[row.CharacterID] {
			quest.HeldBy = heldByHidden
		} else {
			id := row.CharacterID
			quest.CharacterID, quest.CharacterName = &id, row.CharacterName
		}
		out.QuestItems = append(out.QuestItems, quest)
	}
	for _, c := range p.characters {
		out.Characters = append(out.Characters, inventoryCharacter{ID: c.ID, Name: c.Name,
			OwnerUsername: c.OwnerUsername, CanEdit: p.editable[c.ID]})
	}
	return out, nil
}

// nameOr is an item's name: its own, else its catalog item's.
func nameOr(custom, catalog *string) string {
	if custom != nil {
		return *custom
	}
	return deref(catalog)
}

// ReadCampaignInventory is GET /campaigns/{entity_id}/inventory, for the campaign's members.
func (h *CharacterRoutes) ReadCampaignInventory(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() (CampaignInventory, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return CampaignInventory{}, err
		}
		q := db.New(h.replica)
		p, err := loadParty(ctx, q, id, userID)
		if err != nil {
			return CampaignInventory{}, err
		}
		return loadInventory(ctx, q, p)
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
