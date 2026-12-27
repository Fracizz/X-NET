package main

func (p *Panel) Mesh(args []string) (MeshView, error) {
	return panelCall[MeshView](p, append([]string{"mesh"}, args...)...)
}
