package database

import (
	"context"
	"time"

	"eddystone/.gen/eddystone/public/model"
	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/lib/pq"
)

// --- goals

type Goal struct {
	ID         int64      `alias:"goal.id" json:"id"`
	SessionID  *int64     `alias:"goal.session_id" json:"session_id"`
	Title      string     `alias:"goal.title" json:"title"`
	WhyMd      string     `alias:"goal.why_md" json:"why_md"`
	Status     GoalStatus `alias:"goal.status" json:"status"`
	TargetOn   *Day       `alias:"goal.target_on" json:"target_on"`
	TargetTime *Clock     `alias:"goal.target_time" json:"target_time"` // refines TargetOn
	// LinkCommitmentIDs are open commitments a suggested goal offers to link; accepting the goal links them.
	LinkCommitmentIDs pq.Int64Array `alias:"goal.link_commitment_ids" json:"link_commitment_ids"`
	CreatedAt         time.Time     `alias:"goal.created_at" json:"created_at"`
	UpdatedAt         time.Time     `alias:"goal.updated_at" json:"updated_at"`
}

var goalCols = ColumnList{tbl.Goal.ID, tbl.Goal.SessionID, tbl.Goal.Title, tbl.Goal.WhyMd, tbl.Goal.Status, tbl.Goal.TargetOn, tbl.Goal.TargetTime, tbl.Goal.LinkCommitmentIds, tbl.Goal.CreatedAt, tbl.Goal.UpdatedAt}

// CreateGoal stores a goal; status is "proposed" when a session suggests it, "active" when the user adds it.
func (s *Store) CreateGoal(ctx context.Context, g Goal) (Goal, error) {
	var out Goal
	links := g.LinkCommitmentIDs
	if links == nil {
		links = pq.Int64Array{}
	}
	err := tbl.Goal.INSERT(tbl.Goal.SessionID, tbl.Goal.Title, tbl.Goal.WhyMd, tbl.Goal.Status, tbl.Goal.TargetOn, tbl.Goal.TargetTime, tbl.Goal.LinkCommitmentIds).
		MODEL(model.Goal{SessionID: g.SessionID, Title: g.Title, WhyMd: g.WhyMd, Status: string(g.Status), TargetOn: timePtr(g.TargetOn), TargetTime: clockPtr(clockOn(g.TargetOn, g.TargetTime)), LinkCommitmentIds: links}).
		RETURNING(goalCols).QueryContext(ctx, s.db, &out)
	return out, err
}

// Goals filters by any of statuses (all when empty) and optionally by the session that proposed them.
func (s *Store) Goals(ctx context.Context, sessionID int64, statuses ...string) ([]Goal, error) {
	cond := Bool(true)
	if len(statuses) > 0 {
		vals := make([]Expression, len(statuses))
		for i, st := range statuses {
			vals[i] = String(st)
		}
		cond = cond.AND(tbl.Goal.Status.IN(vals...))
	}
	if sessionID != 0 {
		cond = cond.AND(tbl.Goal.SessionID.EQ(Int64(sessionID)))
	}
	out := []Goal{}
	err := SELECT(goalCols).FROM(tbl.Goal).WHERE(cond).
		ORDER_BY(tbl.Goal.TargetOn.ASC().NULLS_LAST(), tbl.Goal.CreatedAt.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Goal(ctx context.Context, id int64) (Goal, error) {
	var out Goal
	err := SELECT(goalCols).FROM(tbl.Goal).WHERE(tbl.Goal.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func (s *Store) UpdateGoal(ctx context.Context, g Goal) (Goal, error) {
	return updateGoal(ctx, s.db, g)
}

func updateGoal(ctx context.Context, db qrm.Queryable, g Goal) (Goal, error) {
	var out Goal
	err := tbl.Goal.UPDATE().SET(
		tbl.Goal.Title.SET(String(g.Title)),
		tbl.Goal.WhyMd.SET(String(g.WhyMd)),
		tbl.Goal.Status.SET(String(string(g.Status))),
		tbl.Goal.TargetOn.SET(dateOrNull(g.TargetOn)),
		tbl.Goal.TargetTime.SET(clockOrNull(clockOn(g.TargetOn, g.TargetTime))),
		tbl.Goal.UpdatedAt.SET(TimestampzExp(NOW())),
	).WHERE(tbl.Goal.ID.EQ(Int64(g.ID))).RETURNING(goalCols).QueryContext(ctx, db, &out)
	return out, notFound(err)
}

// AcceptGoal saves an accepted goal, links those of ids that are still open and have no goal
// to it, and clears its offered links, in one transaction.
func (s *Store) AcceptGoal(ctx context.Context, g Goal, ids []int64) (Goal, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Goal{}, err
	}
	defer tx.Rollback() //nolint:errcheck
	out, err := updateGoal(ctx, tx, g)
	if err != nil {
		return Goal{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE commitment SET goal_id = $1 WHERE id = ANY($2) AND status = 'active' AND goal_id IS NULL`, g.ID, pq.Int64Array(ids))
	if err != nil {
		return Goal{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE goal SET link_commitment_ids = '{}' WHERE id = $1`, g.ID); err != nil {
		return Goal{}, err
	}
	out.LinkCommitmentIDs = nil
	return out, tx.Commit()
}

func (s *Store) DeleteGoal(ctx context.Context, id int64) error {
	_, err := tbl.Goal.DELETE().WHERE(tbl.Goal.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}
