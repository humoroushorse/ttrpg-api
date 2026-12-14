package tabletop

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Player view (docs/vtt/lld-dnd.md, "Player view"): a DM reads the table as one of its players would, or as a new
// player with no characters, on the scene the DM has open. The state, the stream and the cards are built by that
// player's viewer, with no curtain. Looking only: nothing is written here, and the tab refuses commands.

// viewAsNewPlayer is view_as for a member with no characters.
const viewAsNewPlayer = "new"

// viewing is whom a DM reads the table as.
type viewing struct {
	UserID   uuid.UUID
	Campaign access.Campaign
	// the DM reading it
	By uuid.UUID
}

// viewingView is the state's `viewing` (VttViewing): whom the DM sees the table as, and where they really are.
type viewingView struct {
	UserID uuid.UUID `json:"user_id"`
	// null while the table has no scene
	SceneID *uuid.UUID `json:"scene_id"`
	// the DM's curtain is down for them; the view shows the scene anyway
	Curtained bool `json:"curtained"`
}

// viewAs reads view_as: nil when it isn't asked for. Only who may (access.ViewAsPlayer) asks it, naming one of the
// campaign's players or a new player.
func viewAs(ctx context.Context, q *db.Queries, who access.Campaign, by uuid.UUID, param *string) (*viewing, error) {
	if param == nil {
		return nil, nil
	}
	if err := who.Require(access.ViewAsPlayer); err != nil {
		return nil, err
	}
	if *param == viewAsNewPlayer {
		// an id no row has: no characters, no member state, no combatants known (uuid.Nil would mean every one)
		player := access.Campaign{ID: who.ID, OwnerID: who.OwnerID, Role: access.Player, Settings: who.Settings}
		return &viewing{UserID: uuid.New(), Campaign: player, By: by}, nil
	}
	notPlayer := httpx.Unprocessable("view_as: one of the campaign's players (their user id), or new")
	userID, err := uuid.Parse(*param)
	if err != nil {
		return nil, notPlayer
	}
	row, err := q.CampaignAccess(ctx, db.CampaignAccessParams{UserID: userID, CampaignID: who.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notPlayer
	}
	if err != nil {
		return nil, err
	}
	member := access.CampaignFrom(who.ID, userID, row.OwnerID, row.Role, row.Settings)
	if member.Role != access.Player {
		return nil, notPlayer
	}
	return &viewing{UserID: userID, Campaign: member, By: by}, nil
}

// tableViewer builds the viewer userID reads the table through: their scene and curtain, the characters they may
// edit, the table's settings. st is the table's state as theirs.
func tableViewer(ctx context.Context, q *db.Queries, campaignID, userID uuid.UUID, who access.Campaign) (*Viewer, db.TableStateRow, error) {
	st, err := tableState(ctx, q, campaignID, userID)
	if err != nil {
		return nil, st, err
	}
	characters, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: campaignID, UserID: userID})
	if err != nil {
		return nil, st, err
	}
	viewer := NewViewer(userID, who, st.ActiveSceneID, st.MemberSceneID, characters)
	viewer.Table = parseTableSettings(st.Settings)
	viewer.Curtain, viewer.Lifted = st.Curtain, st.CurtainLifted
	return viewer, st, nil
}

// on pins the view to the scene the DM has open, and says where the player really is.
func (vw *viewing) on(viewer *Viewer, st db.TableStateRow, scene uuid.UUID) viewingView {
	viewer.Pinned, viewer.ViewedBy = &scene, vw.By
	where := st.ActiveSceneID
	if st.MemberSceneID != nil {
		where = st.MemberSceneID
	}
	return viewingView{UserID: vw.UserID, SceneID: where, Curtained: st.Curtain && !st.CurtainLifted}
}
