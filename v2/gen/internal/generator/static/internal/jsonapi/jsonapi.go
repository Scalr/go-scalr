// Package jsonapi holds the JSON:API mechanics of the generated client: writing
// relationships from IDs and resolving included resources. It is internal, so these
// details are not part of the client's API.
package jsonapi

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/scalr/go-scalr/v2/gen/internal/generator/static/value"
)

// identifier is a JSON:API resource identifier object.
type identifier struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// relationship is a JSON:API relationship object.
type relationship struct {
	Data any `json:"data"`
}

// ToOne returns the relationship object of a to-one relationship set to id, or
// {"data": null} if id is explicitly null. Callers only pass set values.
func ToOne(resourceType string, id *value.Value[string]) any {
	if v, ok := id.Value(); ok {
		return relationship{Data: identifier{Type: resourceType, ID: v}}
	}
	return relationship{Data: nil}
}

// ToMany returns the relationship object of a to-many relationship set to ids; an
// explicit null clears it ({"data": []}). Callers only pass set values.
func ToMany(resourceType string, ids *value.Value[[]string]) any {
	v, _ := ids.Value()
	return Identifiers(resourceType, v)
}

// Identifiers returns {"data": [identifiers]} for ids, the body of the operations that
// add, replace or remove the members of a to-many relationship.
func Identifiers(resourceType string, ids []string) any {
	data := make([]identifier, len(ids))
	for i, id := range ids {
		data[i] = identifier{Type: resourceType, ID: id}
	}
	return relationship{Data: data}
}

// PopulateIncludes replaces the resources referenced by relationships (a pointer to a
// generated …Relationships struct) with their full versions from included, the
// document's "included" member. Included resources that refer to other included ones
// are resolved too.
func PopulateIncludes(relationships any, included []json.RawMessage) error {
	if len(included) == 0 {
		return nil
	}
	index := make(map[identifier]json.RawMessage, len(included))
	for _, raw := range included {
		var id identifier
		if err := json.Unmarshal(raw, &id); err != nil {
			return fmt.Errorf("decode included resource: %w", err)
		}
		index[id] = raw
	}
	return populate(reflect.ValueOf(relationships), index, map[identifier]bool{})
}

// populate resolves the relationship fields of rels (pointer to struct). resolving holds
// the resources being resolved on the current path, so reference cycles end.
func populate(rels reflect.Value, index map[identifier]json.RawMessage, resolving map[identifier]bool) error {
	if rels.Kind() != reflect.Pointer || rels.IsNil() || rels.Elem().Kind() != reflect.Struct {
		return nil
	}
	s := rels.Elem()
	for i := range s.NumField() {
		f := s.Field(i)
		switch {
		case f.Kind() == reflect.Pointer && f.Type().Elem().Kind() == reflect.Struct:
			if err := resolve(f, index, resolving); err != nil {
				return err
			}
		case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.Pointer:
			for j := range f.Len() {
				if err := resolve(f.Index(j), index, resolving); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// resolve replaces ref (a non-nil *Resource with ID and Type) with the included resource
// it refers to, if there is one.
func resolve(ref reflect.Value, index map[identifier]json.RawMessage, resolving map[identifier]bool) error {
	if ref.IsNil() {
		return nil
	}
	res := ref.Elem()
	idField, typeField := res.FieldByName("ID"), res.FieldByName("Type")
	if !idField.IsValid() || !typeField.IsValid() {
		return nil
	}
	key := identifier{Type: typeField.String(), ID: idField.String()}
	raw, ok := index[key]
	if !ok || resolving[key] {
		return nil
	}
	full := reflect.New(res.Type())
	if err := json.Unmarshal(raw, full.Interface()); err != nil {
		return fmt.Errorf("decode included %s %s: %w", key.Type, key.ID, err)
	}
	resolving[key] = true
	defer delete(resolving, key)
	if nested := full.Elem().FieldByName("Relationships"); nested.IsValid() && nested.CanAddr() {
		if err := populate(nested.Addr(), index, resolving); err != nil {
			return err
		}
	}
	ref.Set(full)
	return nil
}
