package setup

// The Home Assistant settings: saving them, trying them and saying how the
// link is doing. The broker's password goes one way only, as a camera's does.

import (
	"context"
	"errors"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/web"
)

// testedBroker is what the last Test was given.
type testedBroker struct {
	token string
	at    time.Time
	cfg   config.MQTT
}

// sameSignIn says two settings send a password to the same place, the same way,
// for the same user.
func sameSignIn(a, b config.MQTT) bool {
	return a.Host == b.Host && a.Port == b.Port && a.TLS == b.TLS && a.User == b.User
}

// brokerFrom builds settings from what the form sent. An empty password box
// means the one held, which is only ever used for the broker and user it was
// typed for: otherwise anyone at the page could have it sent elsewhere.
func (s *Setup) brokerFrom(in web.HomeAssistantInput, held config.MQTT) (config.MQTT, error) {
	m := config.MQTT{On: in.On, Host: in.Host, Port: in.Port, TLS: in.TLS, User: in.User, Prefix: in.Prefix, PageURL: in.PageURL}
	m.Fill()
	s.mu.Lock()
	tested := s.tested
	s.mu.Unlock()
	switch {
	case in.RemovePassword:
	case in.Password != "":
		m.Password = in.Password
	case m.User == "": // signing in was taken out altogether
	case tested != nil && in.Token == tested.token && s.o.Now().Sub(tested.at) < draftLife && sameSignIn(m, tested.cfg):
		m.Password = tested.cfg.Password
	case held.Password == "":
	case sameSignIn(m, held):
		m.Password = held.Password
	default:
		return m, errors.New("The broker's address, port, TLS or user name changed, so type the password again, or tick Remove the password.")
	}
	return m, m.Check()
}

// SetHomeAssistant saves the Home Assistant settings and applies them at once.
// The cameras are not touched.
func (s *Setup) SetHomeAssistant(in web.HomeAssistantInput) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		m, err := s.brokerFrom(in, c.MQTT)
		if err != nil {
			return err
		}
		if in.ProxyFrom != nil && s.o.ProxyFromFlag == "" {
			a, err := config.ParseProxyFrom(*in.ProxyFrom)
			if err != nil {
				return err
			}
			c.ProxyFrom = ""
			if a.IsValid() {
				c.ProxyFrom = a.String()
			}
		}
		c.MQTT = m
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.mu.Lock()
	s.tested = nil
	s.mu.Unlock()
	s.o.Log.Info("the Home Assistant settings were saved", "on", c.MQTT.On, "proxyFrom", s.proxyFrom(c))
	if s.o.HomeAssistant != nil {
		s.o.HomeAssistant.Apply(c.MQTT)
	}
	return nil
}

// TestHomeAssistant tries to connect with what was typed. Nothing is saved.
func (s *Setup) TestHomeAssistant(ctx context.Context, in web.HomeAssistantInput) (line, token string, err error) {
	in.On = true // there must be an address to try
	m, err := s.brokerFrom(in, s.current().MQTT)
	if err != nil {
		return "", "", err
	}
	if s.o.HomeAssistant == nil {
		return "", "", errors.New("This copy of LiferCam cannot talk to Home Assistant.")
	}
	token = newToken()
	s.mu.Lock()
	s.tested = &testedBroker{token: token, at: s.o.Now(), cfg: m}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.o.HomeAssistant.Test(ctx, m); err != nil {
		return "The test failed: " + err.Error() + ".", token, nil
	}
	return "Connected. The broker accepted this.", token, nil
}

// TestAlert sends one test event on the link as it is saved.
func (s *Setup) TestAlert(ctx context.Context) error {
	if s.o.HomeAssistant == nil {
		return errors.New("This copy of LiferCam cannot talk to Home Assistant.")
	}
	return s.o.HomeAssistant.TestAlert(ctx)
}

func (s *Setup) homeAssistantView(m config.MQTT) web.HomeAssistantView {
	v := web.HomeAssistantView{On: m.On, Host: m.Host, Port: m.Port, TLS: m.TLS, User: m.User,
		HasPassword: m.Password != "", Prefix: m.Prefix, PageURL: m.PageURL}
	if s.o.HomeAssistant != nil {
		st := s.o.HomeAssistant.Status()
		v.Connected, v.Since, v.Problem = st.Connected, st.Since, st.Problem
	}
	return v
}
