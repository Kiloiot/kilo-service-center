package blueprint

import "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"

// formatProgram is a payload format with its conditions and functions parsed.
type formatProgram struct {
	format     *blueprint.PayloadFormat
	components []componentProgram
	virtual    []virtualProgram
}

type componentProgram struct {
	*blueprint.PayloadComponent
	condition, function expression
}

type virtualProgram struct {
	name                string
	condition, function expression
}

// compileFormat checks the layout of a format and parses every expression in it.
func compileFormat(format *blueprint.PayloadFormat) (*formatProgram, error) {
	if err := format.CheckLayout(); err != nil {
		return nil, err
	}
	all := make(map[string]bool, len(format.Components))
	for i := range format.Components {
		all[format.Components[i].Name] = format.Components[i].Numeric()
	}
	program := &formatProgram{format: format}
	if err := program.addComponents(all); err != nil {
		return nil, err
	}
	if err := program.addVirtual(all); err != nil {
		return nil, err
	}
	return program, nil
}

// addComponents lets a condition use the components described before its own, and a function use all of them
// (AL 1.1.0 sections 2.2.11 and 2.2.12).
func (p *formatProgram) addComponents(all map[string]bool) error {
	described := make(map[string]bool, len(all))
	for i := range p.format.Components {
		component := &p.format.Components[i]
		condition, err := compileExpression(component.Name, component.Condition, expressionScope{components: described, payload: true})
		if err != nil {
			return err
		}
		if component.Func != "" && !component.Numeric() {
			return invalidExpression(component.Name, errFunctionOnText)
		}
		function, err := compileExpression(component.Name, component.Func, expressionScope{components: all, current: true})
		if err != nil {
			return err
		}
		p.components = append(p.components, componentProgram{component, condition, function})
		described[component.Name] = component.Numeric()
	}
	return nil
}

func (p *formatProgram) addVirtual(all map[string]bool) error {
	for _, value := range p.format.Virtual {
		condition, err := compileExpression(value.Name, value.Condition, expressionScope{components: all, payload: true})
		if err != nil {
			return err
		}
		function, err := compileExpression(value.Name, value.Func, expressionScope{components: all})
		if err != nil {
			return err
		}
		if function == nil {
			return invalidExpression(value.Name, errUnexpectedEndOfExpression)
		}
		p.virtual = append(p.virtual, virtualProgram{value.Name, condition, function})
	}
	return nil
}

// compileExpression returns nil for an empty text: there is no condition or no function.
func compileExpression(name, text string, scope expressionScope) (expression, error) {
	if text == "" {
		return nil, nil
	}
	parsed, err := parseExpression(text, scope)
	if err != nil {
		return nil, invalidExpression(name, err)
	}
	return parsed, nil
}

func invalidExpression(name string, err error) error {
	return &blueprint.DecodeError{Token: blueprint.ErrInvalidExpression, Component: name, Detail: err.Error()}
}
