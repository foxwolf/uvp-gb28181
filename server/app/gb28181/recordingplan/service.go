package recordingplan

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/recordingplan/schedule"
)

type DomainError struct {
	Code    string
	Message string
	Details map[string]int
}

func (e *DomainError) Error() string { return e.Message }
func (e *DomainError) Is(target error) bool {
	other, ok := target.(*DomainError)
	return ok && e.Code == other.Code
}

var (
	ErrPlanNotFound         = &DomainError{Code: "RECORDING_PLAN_NOT_FOUND", Message: "录像计划不存在"}
	ErrPlanNameInvalid      = &DomainError{Code: "RECORDING_PLAN_NAME_INVALID", Message: "计划名称不能为空且不能超过 128 个字符"}
	ErrPlanPeriodInvalid    = &DomainError{Code: "RECORDING_PLAN_PERIOD_INVALID", Message: "录像时段配置不合法"}
	ErrPlanRetentionInvalid = &DomainError{Code: "RECORDING_PLAN_RETENTION_INVALID", Message: "录像保存天数需为 0-365 的整数（0 表示沿用全局默认）"}
	ErrPlanHasBindings      = &DomainError{Code: "RECORDING_PLAN_HAS_BINDINGS", Message: "录像计划仍有关联通道，不能删除"}
)

type PlanInput struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Enabled     bool              `json:"enabled"`
	Periods     []schedule.Period `json:"periods"`
	// RetentionDays 是录像保存天数：0 表示沿用全局默认，1-365 表示覆盖全局。
	// 用指针区分「未传」与「显式传 0」：老客户端不传该字段时，更新计划不能把
	// 已经配置好的保存天数静默抹回全局默认。
	RetentionDays *int `json:"retentionDays"`
}

type PlanDetail struct {
	ID            uint64            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Enabled       bool              `json:"enabled"`
	RetentionDays int               `json:"retentionDays"`
	Version       uint64            `json:"version"`
	OwnerDeptID   uint              `json:"ownerDeptId"`
	Periods       []schedule.Period `json:"periods"`
	CreatedAt     time.Time         `json:"createdAt"`
	UpdatedAt     time.Time         `json:"updatedAt"`
}

type PlanSummary struct {
	ID            uint64            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Enabled       bool              `json:"enabled"`
	RetentionDays int               `json:"retentionDays"`
	Version       uint64            `json:"version"`
	ChannelCount  int64             `json:"channelCount"`
	Periods       []schedule.Period `json:"periods"`
	UpdatedAt     time.Time         `json:"updatedAt"`
}

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func NewService(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

func (s *Service) Create(ctx context.Context, ownerDeptID, actorID uint, input PlanInput) (*PlanDetail, error) {
	name, periods, retention, err := validatePlanInput(input)
	if err != nil {
		return nil, err
	}
	retentionDays := 0
	if retention != nil {
		retentionDays = *retention
	}
	plan := &models.GbRecordingPlan{
		Name: name, Description: strings.TrimSpace(input.Description), RetentionDays: retentionDays,
		Status:  boolStatus(input.Enabled),
		Version: 1, OwnerDeptID: ownerDeptID, CreatedBy: actorID, UpdatedBy: actorID,
	}
	periodRows := makePeriodRows(periods)
	if err := NewRepository(s.db).CreatePlan(ctx, plan, periodRows); err != nil {
		return nil, err
	}
	return planDetail(plan, periods), nil
}

func (s *Service) Get(ctx context.Context, ownerDeptID uint, planID uint64) (*PlanDetail, error) {
	plan, err := findPlan(s.db.WithContext(ctx), ownerDeptID, planID)
	if err != nil {
		return nil, err
	}
	periods, err := loadPeriods(s.db.WithContext(ctx), planID)
	if err != nil {
		return nil, err
	}
	return planDetail(plan, periods), nil
}

func (s *Service) Page(ctx context.Context, ownerDeptID uint, keyword string, page, pageSize int) ([]models.GbRecordingPlan, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	if pageSize > 100 {
		pageSize = 100
	}
	query := s.db.WithContext(ctx).Model(&models.GbRecordingPlan{}).Where("owner_dept_id = ?", ownerDeptID)
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		query = query.Where("name LIKE ?", "%"+keyword+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []models.GbRecordingPlan
	err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error
	return rows, total, err
}

func (s *Service) PageSummaries(ctx context.Context, ownerDeptID uint, keyword string, enabled *bool, page, pageSize int) ([]PlanSummary, int64, error) {
	page, pageSize = normalizePage(page, pageSize)
	query := s.db.WithContext(ctx).Model(&models.GbRecordingPlan{}).Where("owner_dept_id = ?", ownerDeptID)
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		query = query.Where("name LIKE ? OR description LIKE ?", "%"+keyword+"%", "%"+keyword+"%")
	}
	if enabled != nil {
		query = query.Where("status = ?", boolStatus(*enabled))
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []struct {
		ID            uint64
		Name          string
		Description   string
		RetentionDays int
		Status        int8
		Version       uint64
		ChannelCount  int64
		UpdatedAt     time.Time
	}
	err := query.Select(`gb_recording_plan.id, gb_recording_plan.name, gb_recording_plan.description,
		gb_recording_plan.retention_days, gb_recording_plan.status, gb_recording_plan.version, gb_recording_plan.updated_at,
		(SELECT COUNT(*) FROM gb_recording_plan_binding b WHERE b.plan_id = gb_recording_plan.id) AS channel_count`).
		Order("gb_recording_plan.id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	result := make([]PlanSummary, 0, len(rows))
	periodByPlan := make(map[uint64][]schedule.Period, len(rows))
	if len(rows) > 0 {
		ids := make([]uint64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		var periodRows []models.GbRecordingPlanPeriod
		if err := s.db.WithContext(ctx).Where("plan_id IN ?", ids).Order("weekday, start_slot, id").Find(&periodRows).Error; err != nil {
			return nil, 0, err
		}
		for _, period := range periodRows {
			periodByPlan[period.PlanID] = append(periodByPlan[period.PlanID], schedule.Period{Weekday: int(period.Weekday), StartSlot: int(period.StartSlot), EndSlot: int(period.EndSlot)})
		}
	}
	for _, row := range rows {
		result = append(result, PlanSummary{ID: row.ID, Name: row.Name, Description: row.Description, Enabled: row.Status == 1, RetentionDays: row.RetentionDays, Version: row.Version, ChannelCount: row.ChannelCount, Periods: periodByPlan[row.ID], UpdatedAt: row.UpdatedAt})
	}
	return result, total, nil
}

func (s *Service) Update(ctx context.Context, ownerDeptID, actorID uint, planID uint64, input PlanInput) (*PlanDetail, error) {
	name, periods, retention, err := validatePlanInput(input)
	if err != nil {
		return nil, err
	}
	var updated models.GbRecordingPlan
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		plan, findErr := findPlan(tx.Clauses(clause.Locking{Strength: "UPDATE"}), ownerDeptID, planID)
		if findErr != nil {
			return findErr
		}
		newVersion := plan.Version + 1
		retentionDays := plan.RetentionDays
		if retention != nil {
			retentionDays = *retention
		}
		result := tx.Model(&models.GbRecordingPlan{}).
			Where("id = ? AND owner_dept_id = ? AND version = ?", planID, ownerDeptID, plan.Version).
			Updates(map[string]any{"name": name, "description": strings.TrimSpace(input.Description), "retention_days": retentionDays, "status": boolStatus(input.Enabled), "version": newVersion, "updated_by": actorID})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("录像计划已被其他请求修改")
		}
		if err := tx.Where("plan_id = ?", planID).Delete(&models.GbRecordingPlanPeriod{}).Error; err != nil {
			return err
		}
		periodRows := makePeriodRows(periods)
		for i := range periodRows {
			periodRows[i].PlanID = planID
		}
		if len(periodRows) > 0 {
			if err := tx.Create(&periodRows).Error; err != nil {
				return err
			}
		}
		channelIDs := tx.Model(&models.GbRecordingPlanBinding{}).Select("channel_id").Where("plan_id = ?", planID)
		if err := tx.Model(&models.GbRecordingPlanChannelState{}).Where("channel_id IN (?)", channelIDs).
			Updates(map[string]any{"plan_version": newVersion, "reconcile_at": s.now(), "lease_owner": "", "lease_until": nil}).Error; err != nil {
			return err
		}
		updated = *plan
		updated.Name = name
		updated.Description = strings.TrimSpace(input.Description)
		updated.RetentionDays = retentionDays
		updated.Status = boolStatus(input.Enabled)
		updated.Version = newVersion
		updated.UpdatedBy = actorID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return planDetail(&updated, periods), nil
}

func (s *Service) SetEnabled(ctx context.Context, ownerDeptID, actorID uint, planID uint64, enabled bool) (*PlanDetail, error) {
	current, err := s.Get(ctx, ownerDeptID, planID)
	if err != nil {
		return nil, err
	}
	return s.Update(ctx, ownerDeptID, actorID, planID, PlanInput{
		Name: current.Name, Description: current.Description, Enabled: enabled, Periods: current.Periods,
		RetentionDays: &current.RetentionDays,
	})
}

func (s *Service) Delete(ctx context.Context, ownerDeptID uint, planID uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := findPlan(tx.Clauses(clause.Locking{Strength: "UPDATE"}), ownerDeptID, planID); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.GbRecordingPlanBinding{}).Where("plan_id = ?", planID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return &DomainError{Code: ErrPlanHasBindings.Code, Message: ErrPlanHasBindings.Message, Details: map[string]int{"channelCount": int(count)}}
		}
		if err := tx.Where("plan_id = ?", planID).Delete(&models.GbRecordingPlanPeriod{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND owner_dept_id = ?", planID, ownerDeptID).Delete(&models.GbRecordingPlan{}).Error
	})
}

func validatePlanInput(input PlanInput) (string, []schedule.Period, *int, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || utf8.RuneCountInString(name) > 128 {
		return "", nil, nil, ErrPlanNameInvalid
	}
	var retentionDays *int
	if input.RetentionDays != nil {
		days := *input.RetentionDays
		if days < 0 || days > 365 {
			return "", nil, nil, ErrPlanRetentionInvalid
		}
		retentionDays = &days
	}
	periods, err := schedule.Normalize(input.Periods, input.Enabled)
	if err != nil {
		return "", nil, nil, &DomainError{Code: ErrPlanPeriodInvalid.Code, Message: err.Error()}
	}
	return name, periods, retentionDays, nil
}

func findPlan(db *gorm.DB, ownerDeptID uint, planID uint64) (*models.GbRecordingPlan, error) {
	var plan models.GbRecordingPlan
	result := db.Where("id = ? AND owner_dept_id = ?", planID, ownerDeptID).Limit(1).Find(&plan)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrPlanNotFound
	}
	return &plan, nil
}

func loadPeriods(db *gorm.DB, planID uint64) ([]schedule.Period, error) {
	var rows []models.GbRecordingPlanPeriod
	if err := db.Where("plan_id = ?", planID).Order("weekday, start_slot, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	periods := make([]schedule.Period, 0, len(rows))
	for _, row := range rows {
		periods = append(periods, schedule.Period{Weekday: int(row.Weekday), StartSlot: int(row.StartSlot), EndSlot: int(row.EndSlot)})
	}
	return periods, nil
}

func makePeriodRows(periods []schedule.Period) []models.GbRecordingPlanPeriod {
	rows := make([]models.GbRecordingPlanPeriod, 0, len(periods))
	for _, period := range periods {
		rows = append(rows, models.GbRecordingPlanPeriod{Weekday: int8(period.Weekday), StartSlot: int16(period.StartSlot), EndSlot: int16(period.EndSlot)})
	}
	return rows
}

func planDetail(plan *models.GbRecordingPlan, periods []schedule.Period) *PlanDetail {
	return &PlanDetail{ID: plan.ID, Name: plan.Name, Description: plan.Description, Enabled: plan.Status == 1, RetentionDays: plan.RetentionDays, Version: plan.Version, OwnerDeptID: plan.OwnerDeptID, Periods: periods, CreatedAt: plan.CreatedAt, UpdatedAt: plan.UpdatedAt}
}

func boolStatus(value bool) int8 {
	if value {
		return 1
	}
	return 0
}
