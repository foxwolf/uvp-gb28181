package migration

import (
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	migrationsfs "uvplatform.com/uvp-gb28181/resource/database/gb28181"
)

// ⛔⛔ 2026-12-09 客户现场：1.1.20 → 1.2.0 升级，启动停在 phase=migration，
// 报 `Error 1146 (42S02): Table 'xxx.gb_zlm_pull_proxy' doesn't exist`。
//
// 根因不是 SQL 写错，而是**文件名顺序**：迁移按字典序执行，
// 2026-12-05-ingress-owner-dept.sql / 2026-12-05-push-ingest-media-switches.sql
// 都排在各自的「建表」脚本（…-pull-proxy.sql / …-push-ingest.sql）**前面**。
// 老库里这两张表还不存在，而这两份脚本只判了「列不存在」就 PREPARE + EXECUTE
// 一条 ALTER ⇒ 动态 DDL 在 EXECUTE 阶段撞 1146，整个启动链路失败。
// 新装环境没事（全量基线已带这两张表），所以只有升级客户会踩。
//
// 这条断言把判据固定下来：**只要某个 ALTER 的目标表是由更靠后的迁移文件创建的，
// 本文件里就必须在它之前做过 information_schema.TABLES 存在性探测。**
// 否则老库升级必然 1146。

var (
	alterTablePattern    = regexp.MustCompile("ALTER TABLE `([a-z0-9_]+)`")
	createTablePattern   = regexp.MustCompile("CREATE TABLE IF NOT EXISTS `([a-z0-9_]+)`")
	tablesProbePattern   = regexp.MustCompile(`information_schema\.TABLES`)
	probeLookaheadWindow = 400
)

// migrationTexts 读取 MySQL 方言的 up 迁移，按字典序（= 执行顺序）返回。
func migrationTexts(t *testing.T) ([]string, []string) {
	t.Helper()
	entries, err := migrationsfs.FS.ReadDir("migrations")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("历史迁移已归档清理,embed 中暂无 migrations 目录,断言空转")
	}
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	ups := FilterUpFiles(names, DialectMySQL)
	texts := make([]string, 0, len(ups))
	for _, name := range ups {
		b, err := migrationsfs.FS.ReadFile("migrations/" + name)
		require.NoErrorf(t, err, "读取迁移 %s 失败", name)
		texts = append(texts, string(b))
	}
	return ups, texts
}

// probeBefore reports whether text[0:limit] contains an information_schema.TABLES
// existence check for tableName.
func probeBefore(text string, limit int, tableName string) bool {
	literal := "TABLE_NAME = '" + tableName + "'"
	head := text
	if limit < len(text) {
		head = text[:limit]
	}
	for _, loc := range tablesProbePattern.FindAllStringIndex(head, -1) {
		end := loc[1] + probeLookaheadWindow
		if end > len(head) {
			end = len(head)
		}
		if strings.Contains(head[loc[1]:end], literal) {
			return true
		}
	}
	return false
}

func TestMySQLAlterTableGuardedWhenTableCreatedLater(t *testing.T) {
	ups, texts := migrationTexts(t)

	// 表 → 创建它的迁移在执行序列中的下标（取最早出现的那个）。
	createdAt := make(map[string]int)
	for i, text := range texts {
		for _, m := range createTablePattern.FindAllStringSubmatch(text, -1) {
			if _, ok := createdAt[m[1]]; !ok {
				createdAt[m[1]] = i
			}
		}
	}

	var offenders []string
	for i, text := range texts {
		for _, m := range alterTablePattern.FindAllStringSubmatchIndex(text, -1) {
			table := text[m[2]:m[3]]
			created, ok := createdAt[table]
			if !ok || created <= i {
				// 表在更早的迁移里就建了（或从来不由迁移建），不存在越序问题。
				continue
			}
			if probeBefore(text, m[0], table) {
				continue
			}
			offenders = append(offenders, ups[i]+" → ALTER TABLE `"+table+"`（该表由后跑的 "+ups[created]+" 创建）")
		}
	}

	require.Emptyf(t, offenders,
		"以下迁移在「建表之前」ALTER 了还不存在的表，老库升级会报 1146 Table doesn't exist、"+
			"启动停在 phase=migration。必须像 2026-12-05-pull-proxy-name.sql 那样先查 "+
			"information_schema.TABLES 判表存在：\n%s", strings.Join(offenders, "\n"))
}
