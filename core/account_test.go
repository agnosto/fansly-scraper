package core

import "testing"

func TestIsFanslyID(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		// Valid Fansly IDs (numeric snowflake-style)
		{"793928278367805440", true},
		{"837364635748286464", true},
		{"123456789012345", true},      // 15 digits (minimum)
		{"12345678901234567890123", true},   // 23 digits
		{"1234567890123456789012345", true},  // 25 digits (maximum)

		// Usernames (must NOT be detected as IDs)
		{"username", false},
		{"user_name", false},
		{"user123", false},
		{"123user", false},
		{"user", false},
		{"", false},

		// Too short to be an ID
		{"12345678901234", false},  // 14 digits
		{"123", false},
		{"1", false},

		// Too long
		{"123456789012345678901234567", false}, // 26 digits

		// Non-numeric
		{"abc123def456ghi789", false},
		{"12345.67890", false},
		{"12345-67890", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := IsFanslyID(tt.input)
			if got != tt.want {
				t.Errorf("IsFanslyID(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}
