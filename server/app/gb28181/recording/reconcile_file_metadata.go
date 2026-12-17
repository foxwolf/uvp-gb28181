package recording

import (
	"regexp"
	"strconv"
	"time"
)

// ZLM 的 MP4 文件名带录制时间，重启漏掉 on_record_mp4 回调时只能靠目录对账
// 发现文件；此时从文件名恢复开始时间/时长，避免这些录像因开始时间为空而在
// 按时间范围查询（含云端录像「按通道」视图）里被过滤掉。
var (
	// 当前内置 ZLM：2026-12-16-19-00-00-0.mp4（日期-时分秒-切片序号）
	zlmDatedRecordFilePattern = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})-(\d{2})-(\d{2})-(\d{2})(?:-\d+)?\.(?i:mp4)$`)
	// 老版本文件名沿用：090000-091000.mp4（同目录按日期分区）
	zlmLegacyRecordFilePattern = regexp.MustCompile(`^(\d{2})(\d{2})(\d{2})-(\d{2})(\d{2})(\d{2})\.(?i:mp4)$`)
)

// parseReconcileFileTimes 从对账扫到的文件名里恢复录像时间信息。
// 返回 nil 表示文件名不符合已知格式，调用方保持「待完善」原样。
func parseReconcileFileTimes(fileName string, recordDate time.Time) (*time.Time, *float64) {
	loc := recordDate.Location()
	if m := zlmDatedRecordFilePattern.FindStringSubmatch(fileName); m != nil {
		year, month, day := atoiParts(m[1], m[2], m[3])
		hour, minute, second := atoiParts(m[4], m[5], m[6])
		start := time.Date(year, time.Month(month), day, hour, minute, second, 0, loc)
		if !sameDateTime(start, year, month, day, hour, minute, second) {
			return nil, nil
		}
		// 文件名不带结束时间，时长仍未知。
		return &start, nil
	}
	if m := zlmLegacyRecordFilePattern.FindStringSubmatch(fileName); m != nil {
		startHour, startMinute, startSecond := atoiParts(m[1], m[2], m[3])
		endHour, endMinute, endSecond := atoiParts(m[4], m[5], m[6])
		start := time.Date(recordDate.Year(), recordDate.Month(), recordDate.Day(), startHour, startMinute, startSecond, 0, loc)
		end := time.Date(recordDate.Year(), recordDate.Month(), recordDate.Day(), endHour, endMinute, endSecond, 0, loc)
		if !sameDateTime(start, recordDate.Year(), int(recordDate.Month()), recordDate.Day(), startHour, startMinute, startSecond) ||
			!sameDateTime(end, recordDate.Year(), int(recordDate.Month()), recordDate.Day(), endHour, endMinute, endSecond) {
			return nil, nil
		}
		if end.Before(start) {
			end = end.AddDate(0, 0, 1)
		}
		seconds := end.Sub(start).Seconds()
		if seconds <= 0 {
			return &start, nil
		}
		return &start, &seconds
	}
	return nil, nil
}

func atoiParts(parts ...string) (int, int, int) {
	a, _ := strconv.Atoi(parts[0])
	b, _ := strconv.Atoi(parts[1])
	c, _ := strconv.Atoi(parts[2])
	return a, b, c
}

func sameDateTime(value time.Time, year, month, day, hour, minute, second int) bool {
	return value.Year() == year && int(value.Month()) == month && value.Day() == day &&
		value.Hour() == hour && value.Minute() == minute && value.Second() == second
}
