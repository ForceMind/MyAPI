package kitutil

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

func GetPointer[T any](v T) *T {
	return &v
}

func Interface2String(inter interface{}) string {
	switch inter.(type) {
	case string:
		return inter.(string)
	case int:
		return fmt.Sprintf("%d", inter.(int))
	case float64:
		return strconv.FormatFloat(inter.(float64), 'f', -1, 64)
	case bool:
		if inter.(bool) {
			return "true"
		} else {
			return "false"
		}
	case nil:
		return ""
	}
	return fmt.Sprintf("%v", inter)
}

func String2Int(str string) int {
	num, err := strconv.Atoi(str)
	if err != nil {
		return 0
	}
	return num
}

func GetUUID() string {
	code := uuid.New().String()
	code = strings.Replace(code, "-", "", -1)
	return code
}

// ChatMessageID identifies the single assistant message produced by the
// Chat converter. A saved legacy item can reproduce the same ID on replay.
func ChatMessageID(responseID string) string {
	if responseID == "" {
		return "msg_" + GetUUID()
	}
	sum := sha256.Sum256([]byte(responseID))
	return fmt.Sprintf("msg_%x", sum[:16])
}

func GetTimestamp() int64 {
	return time.Now().Unix()
}
