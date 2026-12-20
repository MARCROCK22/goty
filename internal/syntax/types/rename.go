package types

// RenameTypeParams returns t with other type parameters, called names, in the place of
// params, and returns those too: they have the same constraints.
func RenameTypeParams(t Type, params []*TypeParam, names []string) (Type, []*TypeParam) {
	renamed := make([]*TypeParam, len(params))
	for i, p := range params {
		renamed[i] = NewTypeParam(NewTypeName(p.obj.pos, p.obj.pkg, names[i], nil), nil)
	}
	smap, ctxt := makeRenameMap(params, renamed), NewContext()
	var check *Checker
	for i, p := range params {
		renamed[i].SetConstraint(check.subst(nopos, p.Constraint(), smap, nil, ctxt))
	}
	return check.subst(nopos, t, smap, nil, ctxt), renamed
}
