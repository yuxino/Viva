package library

import (
	"errors"
	"io/fs"
	"path"
)

func (l *Library) CreateFolder(name string) error {
	if !validPath(name) {
		return ErrInvalidPath
	}
	parent, err := l.directory(path.Dir(name))
	if err != nil {
		return err
	}
	defer parent.Close()
	if err = parent.Mkdir(path.Base(name), 0755); err != nil {
		return err
	}
	syncDir(parent)
	return l.checkParent(parent, name)
}

// Rename moves the saved file without persisting any unsaved editor text.
// A successful return carries the same draft with the new path and revision.
func (l *Library) Rename(doc Document, newPath string) (Document, error) {
	if !documentPath(doc.Path) || !documentPath(newPath) {
		return doc, ErrInvalidPath
	}
	lock, err := l.writeLock()
	if err != nil {
		return doc, err
	}
	defer lock.Close()
	from, err := l.directory(path.Dir(doc.Path))
	if err != nil {
		return doc, err
	}
	defer from.Close()
	to, err := l.directory(path.Dir(newPath))
	if err != nil {
		return doc, err
	}
	defer to.Close()
	raw, st, err := l.current(from, doc)
	if err != nil {
		return doc, err
	}
	if newPath == doc.Path {
		return doc, nil
	}
	if err = l.checkParent(from, doc.Path); err != nil {
		return doc, err
	}
	if err = l.checkParent(to, newPath); err != nil {
		return doc, err
	}
	if err = renameNew(l.root, doc.Path, newPath, st); err != nil {
		return doc, err
	}
	syncDir(from)
	if path.Dir(doc.Path) != path.Dir(newPath) {
		syncDir(to)
	}
	renamed := doc
	renamed.Path = newPath
	renamed.Revision = l.revision(newPath, raw, st)
	renamed.HistoryWarning = l.moveHistory(doc.Path, newPath) != nil
	return renamed, nil
}

func (l *Library) moveHistory(from, to string) error {
	dir, err := openDir(l.state, historyDir+"/"+l.workspaceID, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	oldName, newName := HistoryKey("document", from), HistoryKey("document", to)
	st, err := dir.Lstat(oldName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return ErrHistory
	}
	if _, err := dir.Lstat(newName); !errors.Is(err, fs.ErrNotExist) {
		return ErrHistory
	}
	// History is private and protected by the application-wide write lock.
	return dir.Rename(oldName, newName)
}
