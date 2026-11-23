package store

type WorkPatch struct {
	Path      string `json:"path"`
	InputHash string `json:"input_sha256,omitempty"`
	Diff      string `json:"diff,omitempty"`
}

func (s *Store) SubmitPatch(bot, key, goal, path string) (Task, error) {
	if len(key) < 1 || len(key) > 128 || path == "" {
		return Task{}, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := submitTx(tx, "internal:patch:"+key, Task{BotID: bot, Goal: goal, Kind: KindPatch})
	if err != nil {
		return t, err
	}
	if _, err = tx.Exec(`INSERT INTO work_patches(task_id,path) VALUES(?,?) ON CONFLICT(task_id) DO NOTHING`, t.ID, path); err != nil {
		return t, err
	}
	var saved string
	if err = tx.QueryRow(`SELECT path FROM work_patches WHERE task_id=?`, t.ID).Scan(&saved); err != nil {
		return t, err
	}
	if saved != path {
		return t, ErrConflict
	}
	return t, s.commitTaskAndEvents(tx)
}

func (s *Store) WorkPatch(id string) (WorkPatch, error) {
	var p WorkPatch
	err := s.db.QueryRow(`SELECT path,input_hash,diff FROM work_patches WHERE task_id=?`, id).Scan(&p.Path, &p.InputHash, &p.Diff)
	return p, err
}

func (s *Store) CompletePatch(id string, version int, hash, diff string) (Task, error) {
	return s.completeChat(id, version, "补丁已生成，可在任务详情核对内容和原文件 SHA-256。未写入原文件，未运行测试。", hash, diff, "", nil)
}
