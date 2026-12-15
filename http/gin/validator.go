package titengin

import (
	"errors"
	"reflect"
	"strings"

	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
)

// dualValidator validates binding tags (gin's convention) and validate tags (go-playground's), because gin
// silently ignores the tag it isn't configured for and the struct then goes unvalidated.
type dualValidator struct {
	binding  *validator.Validate
	validate *validator.Validate
}

func newValidator() *dualValidator {
	return &dualValidator{binding: newEngine("binding"), validate: newEngine("validate")}
}

// RegisterValidation registers a custom validation rule for both binding and validate tags, so one rule name works
// whichever tag a struct uses.
// It must be called after New (which installs the validator).
func RegisterValidation(tag string, fn validator.Func) error {
	v, ok := binding.Validator.(*dualValidator)
	if !ok {
		return errors.New("titengin: gin's validator was replaced after titengin.New")
	}

	return errors.Join(v.binding.RegisterValidation(tag, fn), v.validate.RegisterValidation(tag, fn))
}

// ValidateStruct follows gin's default validator: structs, pointers to structs, and slices/arrays of them.
func (v *dualValidator) ValidateStruct(obj any) error {
	if obj == nil {
		return nil
	}

	value := reflect.ValueOf(obj)

	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return nil
		}

		if value.Elem().Kind() != reflect.Struct {
			return v.ValidateStruct(value.Elem().Interface())
		}

		return v.validateStruct(obj)
	case reflect.Struct:
		return v.validateStruct(obj)
	case reflect.Slice, reflect.Array:
		return v.validateEach(value)
	default:
		return nil
	}
}

// Engine returns the validator for binding tags, as gin's default validator does.
// Register custom rules on both engines with RegisterValidation.
func (v *dualValidator) Engine() any { return v.binding }

// validateStruct runs both engines and merges their field errors.
func (v *dualValidator) validateStruct(obj any) error {
	var all validator.ValidationErrors

	for _, engine := range []*validator.Validate{v.binding, v.validate} {
		err := engine.Struct(obj)
		if err == nil {
			continue
		}

		var verrs validator.ValidationErrors
		if !errors.As(err, &verrs) {
			return err // InvalidValidationError: a programming error, report as is
		}

		all = append(all, verrs...)
	}

	if len(all) == 0 {
		return nil
	}

	return all
}

// validateEach validates every element of a slice or array, as gin does.
func (v *dualValidator) validateEach(value reflect.Value) error {
	var errs binding.SliceValidationError

	for i := range value.Len() {
		if err := v.ValidateStruct(value.Index(i).Interface()); err != nil {
			errs = append(errs, err)
		}
	}

	if len(errs) == 0 {
		return nil
	}

	return errs
}

// newEngine builds a validator reading tag, reporting JSON field names ("email", not "Email") so errors can be
// returned to clients as is.
func newEngine(tag string) *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	v.SetTagName(tag)
	v.RegisterTagNameFunc(jsonFieldName)

	return v
}

func jsonFieldName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")

	switch name {
	case "-":
		return ""
	case "":
		return f.Name
	default:
		return name
	}
}
