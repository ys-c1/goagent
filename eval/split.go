package eval

import (
	"fmt"
	"hash/fnv"
	"math/rand"
	"sort"
	"strings"
)

// 实验对照的四组划分键（粒度从细到粗）。
var ExperimentKeys = []string{"sample_id", "session_id", "conversation_id", "user_id"}

// ProductionKey 是流水线入口唯一放行的生产划分键（用户维度唯一键）。
const ProductionKey = "user_id"

// KeyGuardError 表示划分键未通过用户维度唯一性闸门。
type KeyGuardError struct {
	Key    string
	Grain  string
	Reason string
}

func (e *KeyGuardError) Error() string {
	return fmt.Sprintf("eval: 划分键 %q（粒度=%s）被入口拦截：%s", e.Key, e.Grain, e.Reason)
}

// keyValue 取样本在候选键上的值；未知键返回 false。
func keyValue(s Sample, key string) (string, bool) {
	switch key {
	case "sample_id":
		return s.ID, true
	case "user_id":
		return s.UserID, true
	case "account_id":
		return s.AccountID, true
	case "session_id":
		return s.SessionID, true
	case "conversation_id":
		return s.ConversationID, true
	case "scenario":
		return s.Scenario, true
	default:
		return "", false
	}
}

func keyGrain(key string) string {
	switch key {
	case "sample_id":
		return GrainSample
	case "session_id":
		return GrainSession
	case "conversation_id":
		return GrainConversation
	case "user_id":
		return GrainUser
	case "account_id":
		return GrainAccount
	case "scenario":
		return GrainScenario
	default:
		return GrainUnknown
	}
}

func keyLabel(key string) string {
	switch key {
	case "sample_id":
		return "样本ID（行级随机）"
	case "session_id":
		return "会话ID"
	case "conversation_id":
		return "对话/线程ID"
	case "user_id":
		return "用户ID"
	case "account_id":
		return "账号ID（与用户1:1）"
	case "scenario":
		return "场景（分桶轴）"
	default:
		return key
	}
}

// AnalyzeKey 反解一个候选划分键相对于用户维度的粒度与函数依赖关系。
//
// 防“同一用户跨两侧”的形式化条件：按该键的不同取值分组切分时，
// 每个用户的全部样本必须只对应一个键值（U→K 单值）。
// 本流水线的入口策略进一步收紧为“键在用户维度上唯一”，即 K↔U 一一对应：
// 每个键值只属于一个用户（K→U），且每个用户只对应一个键值（U→K）。
func AnalyzeKey(samples []Sample, key string) KeyCatalogEntry {
	e := KeyCatalogEntry{Key: key, Label: keyLabel(key), Grain: keyGrain(key)}
	if _, ok := keyValue(samples[0], key); !ok {
		e.GuardReason = fmt.Sprintf("未知键 %q：schema 中不存在该字段，无法作为划分键", key)
		return e
	}

	keyToUsers := map[string]map[string]struct{}{}
	userToKeys := map[string]map[string]struct{}{}
	for _, s := range samples {
		kv, _ := keyValue(s, key)
		if keyToUsers[kv] == nil {
			keyToUsers[kv] = map[string]struct{}{}
		}
		keyToUsers[kv][s.UserID] = struct{}{}
		if userToKeys[s.UserID] == nil {
			userToKeys[s.UserID] = map[string]struct{}{}
		}
		userToKeys[s.UserID][kv] = struct{}{}
	}
	e.DistinctValues = len(keyToUsers)
	e.DistinctUsers = len(userToKeys)
	for _, us := range keyToUsers {
		if len(us) > 1 {
			e.KeyValuesManyUsers++
		}
	}
	for _, ks := range userToKeys {
		if len(ks) > 1 {
			e.UsersManyKeys++
		}
	}
	e.UserDimensionUnique = e.KeyValuesManyUsers == 0 && e.UsersManyKeys == 0 &&
		e.DistinctValues == e.DistinctUsers

	switch {
	case key == "scenario":
		e.AllowedForUserSplit = false
		e.GuardReason = "scenario 是指标分桶轴而非用户切分键：每个用户横跨多个场景，按场景切分会改变评测目标（场景泛化），不能用于用户不相交切分"
	case e.UserDimensionUnique:
		e.AllowedForUserSplit = true
		e.GuardReason = fmt.Sprintf("键值数=%d 与用户数=%d 一一对应，满足用户维度唯一，放行", e.DistinctValues, e.DistinctUsers)
	case e.KeyValuesManyUsers > 0 && e.UsersManyKeys > 0:
		e.GuardReason = fmt.Sprintf("键与用户为多对多：%d 个键值跨多用户、%d 个用户对应多个键值；按键分组切分必然把同一用户拆到两侧", e.KeyValuesManyUsers, e.UsersManyKeys)
	case e.UsersManyKeys > 0:
		e.GuardReason = fmt.Sprintf("粒度细于用户：%d 个用户各对应多个键值（如同一用户的多条会话/样本）；随机划分键值会使同一用户跨训练/评测两侧", e.UsersManyKeys)
	default:
		e.GuardReason = fmt.Sprintf("粒度粗于用户：%d 个键值覆盖多个用户；按该键切分虽然不会拆开用户，但回答的是组织/租户级泛化轴，不符合本入口的用户维度唯一策略", e.KeyValuesManyUsers)
	}
	return e
}

// ValidateUserSplitKey 是流水线入口的划分键硬闸门：不满足用户维度 1:1 即拒绝。
func ValidateUserSplitKey(samples []Sample, key string) error {
	info := AnalyzeKey(samples, key)
	if info.Grain == GrainUnknown {
		return &KeyGuardError{Key: key, Grain: info.Grain, Reason: info.GuardReason}
	}
	if !info.AllowedForUserSplit {
		return &KeyGuardError{Key: key, Grain: info.Grain, Reason: info.GuardReason}
	}
	return nil
}

// seededKeySeed 为每个键派生稳定但互不相同的切分随机种子。
func seededKeySeed(base int64, key string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(key))
	return uint64(base)<<1 ^ h.Sum64()
}

// GroupedSplit 按 key 的不同取值做分组 80/20 留出：同一键值的全部样本
// 必须落在同一侧。返回的 Split 附带跨侧用户与泄漏样本统计。
func GroupedSplit(samples []Sample, key string, cfg AuditConfig) (*Split, error) {
	if _, ok := keyValue(samples[0], key); !ok {
		return nil, &KeyGuardError{Key: key, Grain: GrainUnknown, Reason: "未知划分键"}
	}
	groupIdx := map[string][]int{}
	var groupOrder []string
	for i, s := range samples {
		kv, _ := keyValue(s, key)
		if _, seen := groupIdx[kv]; !seen {
			groupOrder = append(groupOrder, kv)
		}
		groupIdx[kv] = append(groupIdx[kv], i)
	}

	seed := seededKeySeed(cfg.Seed, key)
	r := rand.New(rand.NewSource(int64(seed)))
	shuffled := append([]string(nil), groupOrder...)
	r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

	target := int(float64(len(samples))*cfg.TestFrac + 0.5)
	testGroups := map[string]bool{}
	testCount := 0
	for _, g := range shuffled {
		if testCount >= target {
			break
		}
		testGroups[g] = true
		testCount += len(groupIdx[g])
	}

	sp := &Split{Key: key, Seed: seed, TestFrac: cfg.TestFrac, GroupsTest: []string{}}
	trainSet := map[int]bool{}
	testSet := map[int]bool{}
	for g, idxs := range groupIdx {
		isTest := testGroups[g]
		if isTest {
			sp.GroupsTest = append(sp.GroupsTest, g)
		}
		for _, i := range idxs {
			if isTest {
				testSet[i] = true
			} else {
				trainSet[i] = true
			}
		}
	}
	// 按下标原序输出，保证结果稳定。
	for i := range samples {
		if testSet[i] {
			sp.TestIdx = append(sp.TestIdx, i)
		} else {
			sp.TrainIdx = append(sp.TrainIdx, i)
		}
	}
	sort.Strings(sp.GroupsTest)
	sp.TrainN = len(sp.TrainIdx)
	sp.TestN = len(sp.TestIdx)

	trainUsers := map[string]bool{}
	testUsers := map[string]bool{}
	userHasTrain := map[string]bool{}
	for _, i := range sp.TrainIdx {
		trainUsers[samples[i].UserID] = true
		userHasTrain[samples[i].UserID] = true
	}
	cross := map[string]bool{}
	leak := 0
	for _, i := range sp.TestIdx {
		u := samples[i].UserID
		testUsers[u] = true
		if trainUsers[u] {
			cross[u] = true
			leak++
		}
	}
	sp.CrossSideUsers = len(cross)
	sp.LeakTestSamples = leak
	if sp.TestN > 0 {
		sp.LeakTestFrac = float64(leak) / float64(sp.TestN)
	}
	_ = testUsers
	return sp, nil
}

// AssertNoUserOverlap 是切分后的兜底断言：合法用户键切分后不得有任何用户跨侧。
func AssertNoUserOverlap(samples []Sample, sp *Split) error {
	trainUsers := map[string]bool{}
	for _, i := range sp.TrainIdx {
		trainUsers[samples[i].UserID] = true
	}
	var cross []string
	seen := map[string]bool{}
	for _, i := range sp.TestIdx {
		u := samples[i].UserID
		if trainUsers[u] && !seen[u] {
			seen[u] = true
			cross = append(cross, u)
		}
	}
	if len(cross) > 0 {
		sort.Strings(cross)
		return fmt.Errorf("eval: 切分后仍有 %d 个用户跨两侧（如 %s），划分键 %q 未通过用户不相交断言",
			len(cross), strings.Join(trimList(cross, 5), ", "), sp.Key)
	}
	return nil
}

func trimList(xs []string, n int) []string {
	if len(xs) <= n {
		return xs
	}
	return append(xs[:n], fmt.Sprintf("...(+%d)", len(xs)-n))
}
