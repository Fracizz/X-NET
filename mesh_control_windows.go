package main

func (p *Panel) Mesh(args []string) (MeshView, error) {
	value, err := p.profile.dispatch(append([]string{"mesh"}, args...))
	if err != nil {
		return MeshView{}, err
	}
	return value.(MeshView), nil
}
