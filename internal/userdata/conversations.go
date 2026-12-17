package userdata

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"time"
)

// Cache only summaries. Text, photos, citations and calculator drafts travel
// together in one chat file. Its location always determines its identity.
type cachedConversation struct {
	file Document
	info ConversationInfo
}

func (d *documents) conversation(f Document) (*Conversation, error) {
	if f.Kind != chatExt {
		return nil, errors.New("that conversation wasn't found")
	}
	data, err := d.read(f, 64<<20)
	if err != nil {
		return nil, err
	}
	var c Conversation
	if json.Unmarshal(data, &c) != nil || c.Chat == nil {
		return nil, errors.New("cannot read this conversation")
	}
	for _, raw := range c.Chat {
		var msg struct{ Role string }
		if json.Unmarshal(raw, &msg) != nil || (msg.Role != "user" && msg.Role != "assistant") {
			return nil, errors.New("invalid chat message")
		}
	}
	c.ID, c.Title, c.Folder, c.Revision = f.ID, d.title(f), f.Folder, revision(f.Path, data)
	for id, path := range c.References {
		c.References[id] = d.resolve(f.Path, path, id).ID
	}
	c.Messages = len(c.Chat)
	if c.Updated.IsZero() {
		c.Updated = f.Modified
	}
	return &c, nil
}

func (s *Store) Conversations() []ConversationInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return nil
	}
	defer d.Close()
	cache := map[string]cachedConversation{}
	out := []ConversationInfo{}
	for _, f := range d.files {
		if f.Kind != chatExt {
			continue
		}
		item := s.chatCache[f.ID]
		if item.file != f {
			c, err := d.conversation(f)
			if err != nil {
				continue
			}
			item = cachedConversation{f, c.ConversationInfo}
		}
		cache[f.ID] = item
		out = append(out, item.info)
	}
	s.chatCache = cache
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}

func (s *Store) SaveConversation(c Conversation) error {
	_, err := s.WriteConversation(c)
	return err
}

func (s *Store) WriteConversation(c Conversation) (ConversationInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return c.ConversationInfo, err
	}
	defer d.Close()
	return d.writeConversation(c)
}

func (d *documents) writeConversation(c Conversation) (ConversationInfo, error) {
	if !conversationID.MatchString(c.ID) {
		return c.ConversationInfo, errors.New("bad conversation id")
	}
	old := d.files[c.ID]
	if old.ID != "" && (old.Kind != chatExt || c.Revision == "") || old.ID == "" && c.Revision != "" {
		return c.ConversationInfo, errors.New("conversation changed on disk. Reopen it")
	}
	if c.Updated.IsZero() {
		c.Updated = time.Now()
	}
	if c.Chat == nil {
		c.Chat = []json.RawMessage{}
	}
	c.Messages = len(c.Chat)
	path, err := d.unique(c.Folder, c.Title, chatExt, old.Path)
	if err != nil {
		return c.ConversationInfo, err
	}
	if old.ID != "" && c.Title == d.title(old) && old.Folder == c.Folder {
		path = old.Path
	}
	tag := d.index.Tags[old.Path]
	tag.ID, tag.Title = c.ID, ""
	if fileStem(c.Title) != c.Title {
		tag.Title = c.Title
	}
	refs := map[string]string{}
	for id, resolved := range c.References {
		if file := d.files[resolved]; file.ID != "" {
			refs[id], _ = filepath.Rel(filepath.Dir(path), file.Path)
		}
	}
	c.References = refs
	c.Folder = "" // no dependency on another profile's folder IDs
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return c.ConversationInfo, err
	}
	if len(data) > 64<<20 {
		return c.ConversationInfo, errors.New("conversation exceeds 64 MB. Start another chat")
	}
	if err = d.put(path, tag, data, c.Revision); err != nil {
		return c.ConversationInfo, err
	}
	c.Revision = revision(path, data)
	c.Title, c.Folder = d.title(d.files[c.ID]), d.files[c.ID].Folder
	return c.ConversationInfo, nil
}

func (s *Store) Conversation(id string) (*Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.conversation(d.files[id])
}

func (s *Store) DeleteConversation(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return err
	}
	defer d.Close()
	return d.remove(id, chatExt)
}

func (s *Store) ChatFolders() []Folder                   { return s.Folders() }
func (s *Store) HasChatFolder(id string) bool            { return folderSet(s.Folders()).find(id) != nil }
func (s *Store) SaveChatFolder(f Folder) (Folder, error) { return s.SaveFolder(f) }
func (s *Store) RemoveChatFolder(id string) (string, error) {
	f := folderSet(s.Folders()).find(id)
	if f == nil {
		return "", errors.New("folder not found")
	}
	return f.Parent, s.RemoveFolder(id)
}
