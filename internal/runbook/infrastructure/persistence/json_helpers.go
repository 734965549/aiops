package persistence

import "encoding/json"

func marshalAnyMap(m map[string]any) ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

func unmarshalAnyMap(data []byte) map[string]any {
	if len(data) == 0 {
		return map[string]any{}
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		return map[string]any{}
	}
	return out
}

// marshalIntSlice/unmarshalIntSlice int 数组 JSONB 编解码（depends_on 序引用专用）——
// 空切片恒 [] 非 null。
func marshalIntSlice(items []int) []byte {
	if items == nil {
		return []byte("[]")
	}
	out, err := json.Marshal(items)
	if err != nil {
		return []byte("[]")
	}
	return out
}

func unmarshalIntSlice(data []byte) []int {
	if len(data) == 0 {
		return []int{}
	}
	out := []int{}
	if err := json.Unmarshal(data, &out); err != nil {
		return []int{}
	}
	return out
}
