package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type PostgresRef struct {
	Host *string `json:"host,omitempty"`
	// +kubebuilder:default=5432
	Port *int `json:"port,omitempty"`
	// +kubebuilder:default=postgres
	AdminDatabase *string `json:"adminDatabase,omitempty"`
	// +kubebuilder:default=postgres
	AdminUsername *string `json:"adminUsername,omitempty"`
	// +kubebuilder:default=postgres-admin
	AdminSecretName *string `json:"adminSecretName,omitempty"`
	// +kubebuilder:default=POSTGRES_PASSWORD
	AdminSecretKey       *string `json:"adminSecretKey,omitempty"`
	AdminSecretNamespace *string `json:"adminSecretNamespace,omitempty"`
}

// PostgresDatabaseSpec defines the desired state of PostgresDatabase
type PostgresDatabaseSpec struct {
	DatabaseName     string `json:"databaseName"`
	DatabaseUsername string `json:"databaseUsername"`
	SecretName       string `json:"secretName"`
	// +kubebuilder:default=password
	SecretKey string `json:"secretKey"`
	// +kubebuilder:validation:Enum=Retain;Delete;DeleteUser
	// +kubebuilder:default=Retain
	DeletionPolicy string `json:"deletionPolicy"`
	// +optional
	PostgresRef *PostgresRef `json:"postgresRef,omitempty"`
}

// PostgresDatabaseStatus defines the observed state of PostgresDatabase.
type PostgresDatabaseStatus struct {
	// For Kubernetes API conventions, see:
	// https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

	// conditions represent the current state of the PostgresDatabase resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	//
	// Standard condition types include:
	// - "Available": the resource is fully functional
	// - "Progressing": the resource is being created or updated
	// - "Degraded": the resource failed to reach or maintain its desired state
	//
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:singular=postgresdatabase,shortName=pgdb
// +kubebuilder:printcolumn:name="Type",type="string",JSONPath=".status.conditions[?(@.type=='Available')].type"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// PostgresDatabase is the Schema for the postgresdatabases API
type PostgresDatabase struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of PostgresDatabase
	// +required
	Spec PostgresDatabaseSpec `json:"spec"`

	// status defines the observed state of PostgresDatabase
	// +optional
	Status PostgresDatabaseStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// PostgresDatabaseList contains a list of PostgresDatabase
type PostgresDatabaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []PostgresDatabase `json:"items"`
}

func init() {
	SchemeBuilder.Register(&PostgresDatabase{}, &PostgresDatabaseList{})
}
