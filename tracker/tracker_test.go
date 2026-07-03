package tracker

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeCreate(t *testing.T) {
	tests := []struct {
		name    string
		in      CreateInput
		want    CreateInput
		wantErr string
	}{
		{
			name: "trims and dedupes",
			in: CreateInput{
				RequestID:   " req-1 ",
				Title:       "  Fix   the\tlogin  ",
				Description: "\r\nStep one\r\n\r\n- two\n\n",
				Labels:      []string{" bug ", "Bug", "ui"},
				Priority:    2,
			},
			want: CreateInput{
				RequestID:   "req-1",
				Title:       "Fix the login",
				Description: "Step one\n\n- two",
				Labels:      []string{"bug", "ui"},
				Priority:    2,
			},
		},
		{
			// A newline in the title would start a second todos.md line.
			name: "title collapses to one line",
			in:   CreateInput{Title: "Real title\n2. [x] Injected item\r\n## Heading more"},
			want: CreateInput{Title: "Real title 2. [x] Injected item ## Heading more"},
		},
		{name: "title empty", in: CreateInput{Title: " \n\t "}, wantErr: "title empty"},
		{name: "title too long", in: CreateInput{Title: strings.Repeat("é", MaxTitleLength+1)}, wantErr: "title is 257 characters"},
		{name: "title at limit", in: CreateInput{Title: strings.Repeat("é", MaxTitleLength)}, want: CreateInput{Title: strings.Repeat("é", MaxTitleLength)}},
		{name: "title control", in: CreateInput{Title: "bell\x07"}, wantErr: "title has a control character"},
		{name: "description too long", in: CreateInput{Title: "t", Description: strings.Repeat("x", MaxDescriptionLength+1)}, wantErr: "description is 10001 characters"},
		{name: "description control", in: CreateInput{Title: "t", Description: "esc\x1b[31m"}, wantErr: "description has a control character"},
		{name: "invalid utf-8", in: CreateInput{Title: "bad \xff"}, wantErr: "not valid UTF-8"},
		{name: "label empty", in: CreateInput{Title: "t", Labels: []string{" "}}, wantErr: "label empty"},
		{name: "label newline", in: CreateInput{Title: "t", Labels: []string{"a\nb"}}, wantErr: "has a control character"},
		{name: "label too long", in: CreateInput{Title: "t", Labels: []string{strings.Repeat("l", MaxLabelLength+1)}}, wantErr: "over the 64 limit"},
		{name: "too many labels", in: CreateInput{Title: "t", Labels: strings.Split("a b c d e f g h i j k", " ")}, wantErr: "11 labels"},
		{name: "priority negative", in: CreateInput{Title: "t", Priority: -1}, wantErr: "priority -1"},
		{name: "priority too low", in: CreateInput{Title: "t", Priority: 5}, wantErr: "priority 5"},
		{name: "request ID charset", in: CreateInput{RequestID: "a/b", Title: "t"}, wantErr: "request ID has character"},
		{name: "request ID too long", in: CreateInput{RequestID: strings.Repeat("r", MaxRequestIDLength+1), Title: "t"}, wantErr: "request ID is 129"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeCreate(tt.in)
			if tt.wantErr != "" {
				if !errors.Is(err, ErrInvalidCreate) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want ErrInvalidCreate containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeCreate: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}
