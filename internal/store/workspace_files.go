package store

import "bothub/internal/workspace"

func (s *Store) ListWorkspaceFiles(bot, path string) ([]workspace.Entry, error) {
	if err := s.BotExists(bot); err != nil {
		return nil, err
	}
	return workspace.ListFiles(s.dir, bot, path)
}

func (s *Store) DownloadWorkspaceFile(bot, path string) ([]byte, error) {
	if err := s.BotExists(bot); err != nil {
		return nil, err
	}
	return workspace.DownloadFile(s.dir, bot, path)
}

func (s *Store) UploadWorkspaceFile(bot, path string, data []byte) error {
	if err := s.BotExists(bot); err != nil {
		return err
	}
	return workspace.UploadFile(s.dir, bot, path, data)
}

func (s *Store) CreateWorkspaceDirectory(bot, parent, name string) error {
	if err := s.BotExists(bot); err != nil {
		return err
	}
	return workspace.CreateDirectory(s.dir, bot, parent, name)
}

func (s *Store) ReadWorkspaceText(bot, path string) (string, string, error) {
	if err := s.BotExists(bot); err != nil {
		return "", "", err
	}
	return workspace.ReadEditorText(s.dir, bot, path)
}

func (s *Store) SaveWorkspaceTextCopy(bot, path, version, name, content string) error {
	if err := s.BotExists(bot); err != nil {
		return err
	}
	return workspace.SaveEditorCopy(s.dir, bot, path, version, name, content)
}
