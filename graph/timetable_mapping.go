package graph

import (
	"errors"

	"github.com/obcode/tallox.go/graph/model"
	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
)

// timetableError maps the timetabling view's refusals. Ends in internalRefusal like every area.
func timetableError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrNotAuthenticated):
		return refusal("UNAUTHENTICATED", "Nicht angemeldet.")
	case errors.Is(err, domain.ErrTimetableForbidden), errors.Is(err, domain.ErrForbidden):
		return refusal("FORBIDDEN", policy.TimetableReason)
	case errors.Is(err, domain.ErrInstanceNotFound):
		return refusal("INSTANCE_NOT_FOUND", err.Error())
	case semesterRefusal(err) != nil:
		return semesterRefusal(err)
	default:
		return internalRefusal("timetable", err)
	}
}

func timetableModel(t domain.Timetable) *model.Timetable {
	out := &model.Timetable{
		Semester:             t.SemesterCode,
		AssignmentsPublished: t.AssignmentsPublished,
		Programmes:           t.Programmes,
		Reviewed:             t.Reviewed,
		ReviewsComplete:      t.ReviewsComplete(),
		Transfers:            make([]*model.TimetableTransfer, 0, len(t.Transfers)),
	}
	for _, tr := range t.Transfers {
		out.Transfers = append(out.Transfers, timetableTransferModel(tr))
	}
	return out
}

func timetableTransferModel(t domain.TimetableTransfer) *model.TimetableTransfer {
	out := &model.TimetableTransfer{
		CourseInstanceID: t.CourseInstanceID.String(),
		TransferredAt:    t.TransferredAt,
		ChangedSince:     t.ChangedSince(),
		Changes:          make([]model.TimetableChange, 0, len(t.Changes)),
	}
	if t.TransferredBy != "" {
		by := t.TransferredBy
		out.TransferredBy = &by
	}
	for _, c := range t.Changes {
		out.Changes = append(out.Changes, model.TimetableChange(c))
	}
	return out
}
