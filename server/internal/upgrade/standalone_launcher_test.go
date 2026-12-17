package upgrade

import "testing"

func TestIsStandaloneLauncherImage(t *testing.T) {
	const root = `D:\app\uvp-gb28181`
	cases := []struct {
		name  string
		image string
		want  bool
	}{
		{"同路径", `D:\app\uvp-gb28181\UVP-GB28181.exe`, true},
		{"大小写不敏感", `d:\APP\uvp-gb28181\uvp-gb28181.EXE`, true},
		{"正斜杠", `D:/app/uvp-gb28181/UVP-GB28181.exe`, true},
		{"长路径前缀", `\\?\D:\app\uvp-gb28181\UVP-GB28181.exe`, true},
		{"带引号", `"D:\app\uvp-gb28181\UVP-GB28181.exe"`, true},
		{"别的目录同名", `D:\other\UVP-GB28181.exe`, false},
		{"子目录同名", `D:\app\uvp-gb28181\bin\UVP-GB28181.exe`, false},
		{"根目录本身", `D:\app\uvp-gb28181`, false},
		{"空路径", ``, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isStandaloneLauncherImage(tc.image, root); got != tc.want {
				t.Fatalf("isStandaloneLauncherImage(%q)=%v want %v", tc.image, got, tc.want)
			}
		})
	}
}
