//go:build billing

package database

import (
	"context"
	"time"
	"uuid"
)

type DPAController struct {
	CompanyName string `json:"company_name"`
	Street      string `json:"street"`
	PostalCode  string `json:"postal_code"`
	City        string `json:"city"`
	Country     string `json:"country"`
	ContactName string `json:"contact_name"`
	Language    string `json:"language"`
}

type DPAAgreement struct {
	DPAController
	ID               uuid.UUID `json:"id"`
	TenantID         uuid.UUID `json:"tenant_id"`
	Version          string    `json:"version"`
	ContactEmail     string    `json:"contact_email"`
	AcceptedByUserID uuid.UUID `json:"accepted_by_user_id"`
	AcceptedByName   string    `json:"accepted_by_name"`
	AcceptedAt       time.Time `json:"accepted_at"`
	Region           string    `json:"region"`
}

func (s *Store) GetDPAAgreement(ctx context.Context, team uuid.UUID) (*DPAAgreement, error) {
	var a DPAAgreement
	var idRaw, tenantRaw, acceptedByRaw string
	err := s.QueryRowOrNil(ctx, `SELECT CAST(id AS VARCHAR), CAST(tenant_id AS VARCHAR), version, language, company_name, street, postal_code, city, country, contact_name, contact_email, CAST(accepted_by_user_id AS VARCHAR), accepted_by_name, accepted_at, region FROM cloud_dpa_agreements WHERE tenant_id=?`,
		[]any{&idRaw, &tenantRaw, &a.Version, &a.Language, &a.CompanyName, &a.Street, &a.PostalCode, &a.City, &a.Country, &a.ContactName, &a.ContactEmail, &acceptedByRaw, &a.AcceptedByName, &a.AcceptedAt, &a.Region}, team.String())
	if err != nil || idRaw == "" {
		return nil, err
	}
	if a.ID, err = uuid.Parse(idRaw); err != nil {
		return nil, err
	}
	if a.TenantID, err = uuid.Parse(tenantRaw); err != nil {
		return nil, err
	}
	if a.AcceptedByUserID, err = uuid.Parse(acceptedByRaw); err != nil {
		return nil, err
	}
	return &a, nil
}

// Store the executed bytes with the acceptance so profile edits and future templates cannot alter a download.
func (s *Store) SaveDPAAgreement(ctx context.Context, a DPAAgreement, document []byte) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO cloud_dpa_agreements
        (id,tenant_id,version,language,company_name,street,postal_code,city,country,contact_name,contact_email,accepted_by_user_id,accepted_by_name,accepted_at,updated_at,region,document)
        VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
        ON CONFLICT (tenant_id) DO UPDATE SET
        id=excluded.id,version=excluded.version,language=excluded.language,company_name=excluded.company_name,
        street=excluded.street,postal_code=excluded.postal_code,city=excluded.city,country=excluded.country,
        contact_name=excluded.contact_name,contact_email=excluded.contact_email,accepted_by_user_id=excluded.accepted_by_user_id,
        accepted_by_name=excluded.accepted_by_name,accepted_at=excluded.accepted_at,updated_at=excluded.updated_at,
        region=excluded.region,document=excluded.document`, a.ID.String(), a.TenantID.String(), a.Version, a.Language, a.CompanyName, a.Street, a.PostalCode, a.City, a.Country, a.ContactName, a.ContactEmail, a.AcceptedByUserID.String(), a.AcceptedByName, a.AcceptedAt, a.AcceptedAt, a.Region, document)
	return err
}

func (s *Store) DPAFile(ctx context.Context, team uuid.UUID, expectedID string) (document []byte, language string, accepted time.Time, err error) {
	err = s.QueryRowOrNil(ctx, `SELECT document,language,accepted_at FROM cloud_dpa_agreements WHERE tenant_id=? AND (? = '' OR CAST(id AS VARCHAR)=?)`, []any{&document, &language, &accepted}, team.String(), expectedID, expectedID)
	return
}
