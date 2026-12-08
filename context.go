package amaro

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

// FormFile returns the header of the first file uploaded under the form
// field name in a multipart/form-data request. It parses the multipart form
// if needed (see http.Request.FormFile), keeping up to 32 MiB in memory and
// the rest in temporary files; the App's body limit still applies. It
// returns http.ErrMissingFile if there is no such field.
func (c *Context) FormFile(name string) (*multipart.FileHeader, error) {
	_, fh, err := c.Request.FormFile(name)
	return fh, err
}

// SaveFile copies the uploaded file to dst on the local filesystem,
// creating dst's parent directories (mode 0750) and truncating dst if it
// exists.
//
// Never build dst from file.Filename or other client input without
// sanitizing it: the client controls that name, and a value such as
// "../../etc/passwd" would write outside the intended directory.
func (c *Context) SaveFile(file *multipart.FileHeader, dst string) error {
	src, err := file.Open()
	if err != nil {
		return err
	}
	defer src.Close()

	if err = os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		return err
	}

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, src)
	return err
}

// Param is a path parameter captured by the router, such as id in
// "/users/:id".
type Param struct {
	// Key is the parameter name, without the ':' or braces.
	Key string
	// Value is the matched path segment (for a wildcard, the rest of the
	// path). It comes from the decoded Request.URL.Path.
	Value string
}

// Context carries one HTTP request through middlewares and the handler: the
// request, the response writer, the path parameters and request-scoped
// values, plus helpers to read input and write responses.
//
// Contexts are pooled. The App returns a Context to its pool when ServeHTTP
// returns and reuses it for another request, so a Context, and the Params
// and Keys it holds, must not be used after the handler returns. To use
// request data in a goroutine that outlives the handler, pass it a Clone,
// or copy the values you need. A Context is not safe for concurrent use.
type Context struct {
	// Request is the incoming request.
	Request *http.Request
	// Writer writes the response. Middlewares may replace it with a
	// wrapper, for example to capture the status code.
	Writer http.ResponseWriter
	// Params holds the path parameters in the order they appear in the
	// route. Read them with PathParam.
	Params []Param // efficient slice instead of map
	// Keys holds request-scoped values set with Set. It is nil until the
	// first Set.
	Keys map[string]interface{}
}

// ContextOption configures a Context created with NewContext.
type ContextOption func(*Context)

// Clone returns a copy of c that a goroutine may keep after the handler
// returns. Params and Keys are copied, so later reuse of c by the pool does
// not affect the copy; Request and Writer are shared, and values stored in
// Keys are copied shallowly.
//
// The response is finished once the handler returns, so the copy must not
// write to Writer after that. Use it to read the request, parameters and
// values in background work.
func (c *Context) Clone() *Context {
	cp := *c // Shallow copy
	// Deep copy Keys
	if c.Keys != nil {
		cp.Keys = make(map[string]interface{}, len(c.Keys))
		for k, v := range c.Keys {
			cp.Keys[k] = v
		}
	}
	// Deep copy Params
	if c.Params != nil {
		cp.Params = make([]Param, len(c.Params))
		copy(cp.Params, c.Params)
	}
	return &cp
}

// Reset prepares c for a new request with w and r, emptying Params and
// Keys. The App calls it when taking a Context from its pool; call it
// yourself only when reusing a Context you created with NewContext, for
// example in tests or a custom Router.
func (c *Context) Reset(w http.ResponseWriter, r *http.Request) {
	c.Request = r
	c.Writer = w
	// Resize params slice to capacity to avoid allocation if possible
	if cap(c.Params) < 10 {
		c.Params = make([]Param, 0, 10)
	} else {
		c.Params = c.Params[:0]
	}
	// Reset Keys (nil them out or create new map if needed)
	if c.Keys != nil {
		clear(c.Keys)
	}
}

// NewContext returns a Context for w and r with room for 10 path
// parameters, then applies options. The App creates its own Contexts; use
// NewContext in tests, for example to call Router.Find directly.
func NewContext(w http.ResponseWriter, r *http.Request, options ...ContextOption) *Context {
	ctx := &Context{
		Request: r,
		Writer:  w,
		Params:  make([]Param, 0, 10),
		Keys:    nil,
	}
	for _, option := range options {
		option(ctx)
	}
	return ctx
}

// String writes s as the response body with the given status code. It does
// not set Content-Type, so net/http sniffs one from the body unless the
// handler sets it first (for example with SetHeader).
func (c *Context) String(statusCode int, s string) error {
	c.Writer.WriteHeader(statusCode)
	_, err := io.WriteString(c.Writer, s)
	return err
}

// JSON encodes v with encoding/json as the response body, with the given
// status code and Content-Type application/json. The body ends with a
// newline. v is encoded before anything is written, so an encoding error is
// returned with the response untouched, and the error handler can still
// send a proper error response.
func (c *Context) JSON(statusCode int, v any) error {
	jb := jsonPool.Get().(*jsonBuffer)
	jb.buf.Reset()
	if err := jb.enc.Encode(v); err != nil {
		jsonPool.Put(jb)
		return err
	}
	c.Writer.Header()["Content-Type"] = headerJSON
	c.Writer.WriteHeader(statusCode)
	_, err := c.Writer.Write(jb.buf.Bytes())
	if jb.buf.Cap() <= maxPooledJSONBuffer {
		jsonPool.Put(jb)
	}
	return err
}

// HTML writes html as the response body with the given status code and
// Content-Type text/html. The string is written as is: escape any untrusted
// data in it (for example with html/template) to avoid cross-site
// scripting.
func (c *Context) HTML(statusCode int, html string) error {
	c.Writer.Header()["Content-Type"] = headerHTML
	c.Writer.WriteHeader(statusCode)
	_, err := io.WriteString(c.Writer, html)
	return err
}

// Redirect sends a redirect to url with statusCode, which should be a 3xx
// code such as http.StatusFound or http.StatusSeeOther. It sets the
// Location header and writes no body. url is used as given: do not pass a
// URL taken from the request without checking it, or the endpoint becomes
// an open redirect.
func (c *Context) Redirect(statusCode int, url string) error {
	c.Writer.Header().Set("Location", url)
	c.Writer.WriteHeader(statusCode)
	return nil
}

// QueryParam returns the first value of the query-string parameter name,
// or "" if it is absent. It has the same semantics as
// url.ParseQuery(rawQuery).Get(name): keys and values are unescaped ("+"
// becomes a space) and pairs containing ';' or invalid escapes are
// skipped. It does not allocate unless the value needs unescaping. Use
// Request.URL.Query to get every value of a repeated parameter.
func (c *Context) QueryParam(name string) string {
	if c.Request == nil {
		return ""
	}
	return lookupQuery(c.Request.URL.RawQuery, name)
}

// PathParam returns the value of the path parameter name captured by the
// router, such as "42" for "/users/:id" and "/users/42", or "" if the route
// has no such parameter. A wildcard parameter such as *filepath holds the
// rest of the path without its leading slash.
func (c *Context) PathParam(name string) string {
	for _, p := range c.Params {
		if p.Key == name {
			return p.Value
		}
	}
	return ""
}

// AddParam appends a path parameter. Routers call it while matching a
// request; handlers normally only read parameters with PathParam.
func (c *Context) AddParam(key, value string) {
	c.Params = append(c.Params, Param{Key: key, Value: value})
}

// SetHeader sets the response header key to value, replacing any existing
// values. Call it before the response status is written.
func (c *Context) SetHeader(key, value string) {
	c.Writer.Header().Set(key, value)
}

// GetHeader returns the first value of the request header key, or "" if it
// is absent. The key is case-insensitive.
func (c *Context) GetHeader(key string) string {
	if c.Request == nil {
		return ""
	}
	return c.Request.Header.Get(key)
}

// SetCookie adds a Set-Cookie header to the response. No attributes are
// added for you: set HttpOnly, Secure and SameSite on cookie as needed.
// Call it before the response status is written.
func (c *Context) SetCookie(cookie *http.Cookie) {
	http.SetCookie(c.Writer, cookie)
}

// GetCookie returns the request cookie called name, or http.ErrNoCookie if
// there is none. Cookie values come from the client and are not
// authenticated.
func (c *Context) GetCookie(name string) (*http.Cookie, error) {
	if c.Request == nil {
		return nil, http.ErrNoCookie
	}
	cookie, err := c.Request.Cookie(name)
	if err != nil {
		return nil, err
	}
	return cookie, nil
}

// Status writes the response status code with no body, for example
// http.StatusNoContent. Headers must be set before calling it, and it can
// only take effect once per response.
func (c *Context) Status(statusCode int) {
	c.Writer.WriteHeader(statusCode)
}

// Set stores value under key for the rest of this request, replacing any
// previous value. Middlewares use it to pass data, such as the
// authenticated user, to later middlewares and the handler. Values are
// dropped when the request ends.
func (c *Context) Set(key string, value interface{}) {
	if c.Keys == nil {
		c.Keys = make(map[string]interface{})
	}
	c.Keys[key] = value
}

// Get returns the value stored under key with Set, and whether it exists.
func (c *Context) Get(key string) (value interface{}, exists bool) {
	if c.Keys != nil {
		value, exists = c.Keys[key]
	}
	return
}

// BindJSON decodes the JSON request body into v, which must be a non-nil
// pointer, then checks the struct's validate tags (see below). Unknown JSON
// fields are ignored.
//
// Failures are returned as *HTTPError values the default error handler can
// send as is: 400 "request body is empty", 400 "invalid request body" for
// malformed JSON (the decoder's message is kept in Internal, not shown),
// 413 when the body exceeds the App's limit, and 400 with a message naming
// the field and rule when validation fails. A v that is not a non-nil
// pointer is a programming error and returns a plain error (a 500).
//
// Validation supports the struct tag validate with comma-separated rules on
// top-level fields: required (a string, slice or map is non-empty, a number
// is non-zero, a pointer or interface is non-nil), min=N and max=N (the
// minimum and maximum value of a numeric field, or the length of a string,
// slice or map). Rules on other kinds of fields always pass.
func (c *Context) BindJSON(v interface{}) error {
	if err := checkPtr(v); err != nil {
		return err
	}
	if c.Request.Body == nil || c.Request.Body == http.NoBody {
		return NewHTTPError(http.StatusBadRequest, "request body is empty")
	}
	if err := json.NewDecoder(c.Request.Body).Decode(v); err != nil {
		return bodyError(err)
	}
	return validationError(validateStruct(v))
}

// BindQuery sets the fields of the struct v points to from the URL query
// string, then checks validate tags as BindJSON does. Only exported fields
// with a query tag are set, for example `query:"page"`; parameters that are
// absent leave the field unchanged. Supported field types are strings,
// signed and unsigned integers, floats, bools, complex numbers, pointers to
// these and slices of these (a slice receives every value of a repeated
// parameter; other fields take the first).
//
// A value that cannot be parsed returns a 400 *HTTPError "invalid query
// parameters"; a validation failure returns a 400 naming the field.
func (c *Context) BindQuery(v interface{}) error {
	if err := checkPtr(v); err != nil {
		return err
	}
	if err := bindData(v, c.Request.URL.Query(), "query"); err != nil {
		return NewHTTPError(http.StatusBadRequest, "invalid query parameters").SetInternal(err)
	}
	return validationError(validateStruct(v))
}

// BindForm sets the fields of the struct v points to from the request form,
// then checks validate tags as BindJSON does. The form is parsed with
// http.Request.ParseForm, so it combines an application/x-www-form-urlencoded
// body (for POST, PUT and PATCH) with the URL query, body values first.
// Fields are matched by their form tag, for example `form:"email"`, with the
// same types and rules as BindQuery. Multipart forms are not parsed; use
// FormFile or Request.ParseMultipartForm for those.
//
// It returns a 400 *HTTPError for a malformed body or a value that cannot
// be parsed, a 413 when the body exceeds the App's limit, and a 400 naming
// the field when validation fails.
func (c *Context) BindForm(v interface{}) error {
	if err := checkPtr(v); err != nil {
		return err
	}
	if err := c.Request.ParseForm(); err != nil {
		return bodyError(err)
	}
	if err := bindData(v, c.Request.Form, "form"); err != nil {
		return NewHTTPError(http.StatusBadRequest, "invalid form fields").SetInternal(err)
	}
	return validationError(validateStruct(v))
}

// bodyError turns a request-body read or decode failure into a client
// error. The decoder's message stays internal: it can quote request data.
func bodyError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return NewHTTPError(http.StatusRequestEntityTooLarge).SetInternal(err)
	}
	return NewHTTPError(http.StatusBadRequest, "invalid request body").SetInternal(err)
}

// validationError marks a failed validate tag as a 400. Its message names
// only the struct field and the rule, so it is safe to show the client.
func validationError(err error) error {
	if err == nil {
		return nil
	}
	return NewHTTPError(http.StatusBadRequest, err.Error()).SetInternal(err)
}

func checkPtr(v interface{}) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return errors.New("binding element must be a non-nil pointer")
	}
	return nil
}

func bindData(ptr interface{}, data map[string][]string, tag string) error {
	// Ptr is guaranteed to be a non-nil pointer by checkPtr
	typ := reflect.TypeOf(ptr).Elem()
	val := reflect.ValueOf(ptr).Elem()

	if typ.Kind() != reflect.Struct {
		return errors.New("binding element must be a struct")
	}

	for i := 0; i < typ.NumField(); i++ {
		typeField := typ.Field(i)
		structField := val.Field(i)

		if !structField.CanSet() {
			continue
		}

		inputFieldName := typeField.Tag.Get(tag)
		if inputFieldName == "" {
			continue
		}

		inputValue, exists := data[inputFieldName]
		if !exists || len(inputValue) == 0 {
			continue
		}

		if err := setField(structField, inputValue); err != nil {
			return err
		}
	}
	return nil
}

func setField(val reflect.Value, inputs []string) error {
	if len(inputs) == 0 {
		return nil
	}
	input := inputs[0]

	switch val.Kind() {
	case reflect.Ptr:
		if val.IsNil() {
			val.Set(reflect.New(val.Type().Elem()))
		}
		return setField(val.Elem(), inputs)

	case reflect.Slice:
		slice := reflect.MakeSlice(val.Type(), len(inputs), len(inputs))
		for i, v := range inputs {
			if err := setField(slice.Index(i), []string{v}); err != nil {
				return err
			}
		}
		val.Set(slice)

	case reflect.String:
		val.SetString(input)

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if num, err := strconv.ParseInt(input, 10, 64); err == nil {
			val.SetInt(num)
		} else {
			return err
		}

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if num, err := strconv.ParseUint(input, 10, 64); err == nil {
			val.SetUint(num)
		} else {
			return err
		}

	case reflect.Float32, reflect.Float64:
		if num, err := strconv.ParseFloat(input, 64); err == nil {
			val.SetFloat(num)
		} else {
			return err
		}

	case reflect.Bool:
		if input == "" {
			val.SetBool(true)
		} else if b, err := strconv.ParseBool(input); err == nil {
			val.SetBool(b)
		} else {
			return err
		}
	case reflect.Complex64, reflect.Complex128:
		if c, err := strconv.ParseComplex(input, 128); err == nil {
			val.SetComplex(c)
		} else {
			return err
		}
	}
	return nil
}

// validateStruct performs basic validation based on struct tags.
// Supported tags: validate:"required,min=X,max=Y"
func validateStruct(s interface{}) error {
	// s is guaranteed to be a non-nil pointer by checkPtr
	val := reflect.ValueOf(s).Elem()
	typ := val.Type()

	if val.Kind() != reflect.Struct {
		return nil // validation only works on structs
	}

	var validationErrors []string

	for i := 0; i < val.NumField(); i++ {
		field := val.Field(i)
		tag := typ.Field(i).Tag.Get("validate")
		if tag == "" {
			continue
		}

		rules := strings.Split(tag, ",")
		for _, rule := range rules {
			if rule == "required" {
				if isZero(field) {
					validationErrors = append(validationErrors, fmt.Sprintf("field '%s' is required", typ.Field(i).Name))
				}
			} else if strings.HasPrefix(rule, "min=") {
				minVal, _ := strconv.Atoi(strings.TrimPrefix(rule, "min="))
				if !checkMin(field, minVal) {
					validationErrors = append(validationErrors, fmt.Sprintf("field '%s' must be at least %d", typ.Field(i).Name, minVal))
				}
			} else if strings.HasPrefix(rule, "max=") {
				maxVal, _ := strconv.Atoi(strings.TrimPrefix(rule, "max="))
				if !checkMax(field, maxVal) {
					validationErrors = append(validationErrors, fmt.Sprintf("field '%s' must be at most %d", typ.Field(i).Name, maxVal))
				}
			}
		}
	}

	if len(validationErrors) > 0 {
		return errors.New(strings.Join(validationErrors, "; "))
	}
	return nil
}

func isZero(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String, reflect.Array, reflect.Slice, reflect.Map:
		return v.Len() == 0
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Ptr, reflect.Interface:
		return v.IsNil()
	}
	return false
}

func checkMin(v reflect.Value, min int) bool {
	switch v.Kind() {
	case reflect.String, reflect.Array, reflect.Slice, reflect.Map:
		return v.Len() >= min
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() >= int64(min)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint() >= uint64(min)
	case reflect.Float32, reflect.Float64:
		return v.Float() >= float64(min)
	}
	return true
}

func checkMax(v reflect.Value, max int) bool {
	switch v.Kind() {
	case reflect.String, reflect.Array, reflect.Slice, reflect.Map:
		return v.Len() <= max
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() <= int64(max)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint() <= uint64(max)
	case reflect.Float32, reflect.Float64:
		return v.Float() <= float64(max)
	}
	return true
}
