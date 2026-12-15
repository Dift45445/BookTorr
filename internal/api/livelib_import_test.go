package api

import "testing"

func TestParseLiveLibCSV(t *testing.T) {
	input := "\uFEFFНазвание;Автор;ISBN;Дата прочтения;Моя оценка\r\n" +
		"\"Тебе, с любовью...\";Бриджит Кеммерер;978-5-00115-259-0;Октябрь 2025 г.;5\r\n" +
		";;;;;;;;;;;;;;;;;;;;;;;;;\r\n" +
		"Молитва босса;Лина Мур;;Июнь 2025 г.;0\r\n"
	rows, err := parseLiveLibCSV([]byte(input))
	if err != nil {
		t.Fatalf("parseLiveLibCSV: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].Title != "Тебе, с любовью..." || rows[0].Author != "Бриджит Кеммерер" ||
		rows[0].ISBN != "978-5-00115-259-0" || rows[0].DateRead != "Октябрь 2025 г." || rows[0].Rating != "5" {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
	if rows[1].Title != "Молитва босса" || rows[1].Author != "Лина Мур" || rows[1].ISBN != "" || rows[1].Rating != "0" {
		t.Fatalf("unexpected second row: %+v", rows[1])
	}
}

func TestParseLiveLibCSVRejectsMissingColumns(t *testing.T) {
	if _, err := parseLiveLibCSV([]byte("Колонка;Другая\nзначение;значение\n")); err == nil {
		t.Fatal("expected an error for a CSV without title/author columns")
	}
	if _, err := parseLiveLibCSV(nil); err == nil {
		t.Fatal("expected an error for an empty CSV")
	}
}

func TestLiveLibAuthorMatch(t *testing.T) {
	cases := []struct {
		csvAuthor string
		dbAuthor  string
		want      bool
	}{
		{"Сара Дж. Маас", "Маас Сара Джанет", true},
		{"Али Хейзелвуд", "Хейзелвуд Эли", true},
		{"Бриджит Кеммерер", "Кеммерер Бриджид", true},
		{"Л. Дж. Шэн", "Шэн Л. Дж.", true},
		{"Дж. Т. Джессинжер", "Джессинжер Джей Ти", true},
		{"Лина Мур", "Мур Лина", true},
		{"Лина Мур", "Мур Кристофер", false},
		{"Мэри Соммер", "Ли Мери", false},
		{"Рина Кент", "Севкара Искандер", false},
	}
	for _, tc := range cases {
		got, score := liveLibAuthorMatch(tc.csvAuthor, tc.dbAuthor)
		if got != tc.want {
			t.Errorf("liveLibAuthorMatch(%q, %q) = %v (score %.2f), want %v", tc.csvAuthor, tc.dbAuthor, got, score, tc.want)
		}
	}
}

func TestLiveLibTitleMatch(t *testing.T) {
	cases := []struct {
		csvTitle string
		dbTitle  string
		dbSeries string
		want     float64
	}{
		{"Виннипегская стена и я", "Виннипегская Cтена и я", "Виннипегская Стена и я", 1},
		{"Синдер и Элла", "Синдер & Элла", "Синдер", 1},
		{"Черный рыцарь", "Чёрный рыцарь", "Королевская Элита", 1},
		{"Парни из Манчестера. Все под контролем", "Все под контролем", "Парни из Манчестера", 1},
		{"Маджериум. Поцелуй в темноте", "Поцелуй в темноте", "Маджериум", 1},
		{"Кожа", "Кожа. Другая книга", "", 0},
	}
	for _, tc := range cases {
		got := liveLibTitleMatchScore(liveLibTitleVariants(tc.csvTitle), tc.dbTitle, tc.dbSeries)
		if tc.want == 0 {
			if got >= 0.9 {
				t.Errorf("title score for %q vs %q = %.2f, want below match threshold", tc.csvTitle, tc.dbTitle, got)
			}
			continue
		}
		if got < tc.want-1e-9 || got > tc.want+1e-9 {
			t.Errorf("title score for %q vs %q = %.2f, want %.2f", tc.csvTitle, tc.dbTitle, got, tc.want)
		}
	}
}

func TestLiveLibRowKeyDeduplicates(t *testing.T) {
	a := liveLibRowKey("Молитва босса", "Лина Мур")
	b := liveLibRowKey("молитва босса!", "Лина  Мур")
	if a != b {
		t.Fatalf("row keys differ: %q vs %q", a, b)
	}
}
