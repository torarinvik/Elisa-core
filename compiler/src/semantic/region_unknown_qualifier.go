package semantic

// withoutContainerRegion returns typ without the region `region` stamped on its
// outermost container. A type written with an unknown region qualifier keeps no
// region, so the lifetime checks make no claims about a region that is not open.
func withoutContainerRegion(typ Type, region string) Type {
	switch container := typ.(type) {
	case *DArrayType:
		if container.Region == region {
			clone := *container
			clone.Region = ""
			return &clone
		}
	case *DictType:
		if container.Region == region {
			clone := *container
			clone.Region = ""
			return &clone
		}
	case *SetType:
		if container.Region == region {
			clone := *container
			clone.Region = ""
			return &clone
		}
	case *CStrType:
		if container.Region == region {
			clone := *container
			clone.Region = ""
			return &clone
		}
	case *ViewType:
		if container.Region == region {
			clone := *container
			clone.Region = ""
			return &clone
		}
	case *SViewType:
		if container.Region == region {
			clone := *container
			clone.Region = ""
			return &clone
		}
	case *GenericInstanceType:
		if container.Region == region {
			clone := *container
			clone.Region = ""
			return &clone
		}
	}
	return typ
}
