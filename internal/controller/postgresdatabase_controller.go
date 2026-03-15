package controller

import (
	"context"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	dbv1alpha1 "github.com/juli3nk/postgres-provisioner/api/v1alpha1"
	"github.com/juli3nk/postgres-provisioner/internal/postgres"
)

// Definitions to manage status conditions
const (
	// typeAvailablePostgresDatabase represents the status of the PostgresDatabase reconciliation
	typeAvailablePostgresDatabase = "Available"
	// typeProgressingPostgresDatabase represents the status used when the PostgresDatabase is being reconciled
	typeProgressingPostgresDatabase = "Progressing"
	// typeDegradedPostgresDatabase represents the status used when the PostgresDatabase has encountered an error
	typeDegradedPostgresDatabase = "Degraded"
)

const finalizer = "postgresdatabase.db.julienk.me/finalizer"

// PostgresDatabaseReconciler reconciles a PostgresDatabase object
type PostgresDatabaseReconciler struct {
	client.Client
	Scheme             *runtime.Scheme
	DefaultPostgresRef *dbv1alpha1.PostgresRef
}

// +kubebuilder:rbac:groups=db.julienk.me,resources=postgresdatabases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=db.julienk.me,resources=postgresdatabases/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=db.julienk.me,resources=postgresdatabases/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.23.1/pkg/reconcile
func (r *PostgresDatabaseReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	log.V(1).Info("Reconciling PostgresDatabase")

	// Fetch the PostgresDatabase instance
	// The purpose is check if the Custom Resource for the Kind PostgresDatabase
	// is applied on the cluster if not we return nil to stop the reconciliation
	instance := &dbv1alpha1.PostgresDatabase{}
	err := r.Get(ctx, req.NamespacedName, instance)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// If the custom resource is not found then it usually means that it was deleted or not created
			// In this way, we will stop the reconciliation
			log.V(1).Info("PostgresDatabase resource not found. Ignoring since object must be deleted")
			return ctrl.Result{}, nil
		}

		// Error reading the object - requeue the request.
		log.Error(err, "Failed to get PostgresDatabase")

		return ctrl.Result{}, err
	}

	postgresRef := r.resolvePostgresRef(instance)

	adminSecret := &corev1.Secret{}
	err = r.Client.Get(ctx, types.NamespacedName{
		Name:      *postgresRef.AdminSecretName,
		Namespace: *postgresRef.AdminSecretNamespace,
	}, adminSecret)
	if err != nil {
		meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
			Type:               typeDegradedPostgresDatabase,
			Status:             metav1.ConditionFalse,
			Reason:             "AdminSecretNotFound",
			Message:            err.Error(),
			ObservedGeneration: instance.Generation,
		})
		if err := r.Status().Update(ctx, instance); err != nil {
			log.Error(err, "Failed to update status")
		}
		return ctrl.Result{}, err
	}
	adminPassword := strings.TrimSpace(string(adminSecret.Data[*postgresRef.AdminSecretKey]))

	adminConn, err := postgres.Connection(*postgresRef.Host, *postgresRef.Port, *postgresRef.AdminUsername, adminPassword, *postgresRef.AdminDatabase)
	if err != nil {
		meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
			Type:               typeDegradedPostgresDatabase,
			Status:             metav1.ConditionFalse,
			Reason:             "AdminConnectionFailed",
			Message:            err.Error(),
			ObservedGeneration: instance.Generation,
		})
		if err := r.Status().Update(ctx, instance); err != nil {
			log.Error(err, "Failed to update status")
		}
		return ctrl.Result{}, err
	}
	defer adminConn.Close(ctx)

	// Check if the CR is being deleted
	if !instance.DeletionTimestamp.IsZero() {
		// The CR is being deleted
		if controllerutil.ContainsFinalizer(instance, finalizer) {
			if instance.Spec.DeletionPolicy == "Delete" {
				if err := postgres.DropDatabase(ctx, adminConn, instance.Spec.DatabaseName); err != nil {
					log.Error(err, "Failed to drop database")
					return ctrl.Result{}, err
				}
				log.Info("Database dropped", "database", instance.Spec.DatabaseName)
			}

			if instance.Spec.DeletionPolicy == "DeleteUser" || instance.Spec.DeletionPolicy == "Delete" {
				if err := postgres.DropUser(ctx, adminConn, instance.Spec.DatabaseUsername, instance.Spec.DatabaseName); err != nil {
					log.Error(err, "Failed to drop user")
					return ctrl.Result{}, err
				}
				log.Info("User dropped", "user", instance.Spec.DatabaseUsername)
			}

			// Remove the finalizer
			controllerutil.RemoveFinalizer(instance, finalizer)
			if err := r.Update(ctx, instance); err != nil {
				log.Error(err, "Failed to remove finalizer")
				return ctrl.Result{}, err
			}
		}

		log.V(1).Info("PostgresDatabase resource deleted")

		return ctrl.Result{}, nil
	}

	// Add the finalizer if it is not present
	if !controllerutil.ContainsFinalizer(instance, finalizer) {
		controllerutil.AddFinalizer(instance, finalizer)
		if err := r.Update(ctx, instance); err != nil {
			log.Error(err, "Failed to add finalizer")
			return ctrl.Result{}, err
		}

		log.V(1).Info("Finalizer added")

		return ctrl.Result{}, nil
	}

	// Fetch the user secret early so the password is available for drift detection.
	userSecret := &corev1.Secret{}
	err = r.Client.Get(ctx, types.NamespacedName{
		Name:      instance.Spec.SecretName,
		Namespace: req.NamespacedName.Namespace,
	}, userSecret)
	if err != nil {
		meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
			Type:               typeDegradedPostgresDatabase,
			Status:             metav1.ConditionFalse,
			Reason:             "UserSecretNotFound",
			Message:            err.Error(),
			ObservedGeneration: instance.Generation,
		})
		if err := r.Status().Update(ctx, instance); err != nil {
			log.Error(err, "Failed to update status")
		}
		return ctrl.Result{}, err
	}
	userPassword := strings.TrimSpace(string(userSecret.Data[instance.Spec.SecretKey]))

	current, err := postgres.GetCurrentState(ctx, adminConn, instance.Spec.DatabaseName, instance.Spec.DatabaseUsername, userPassword)
	if err != nil {
		meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
			Type:               typeDegradedPostgresDatabase,
			Status:             metav1.ConditionFalse,
			Reason:             "GetCurrentStateFailed",
			Message:            err.Error(),
			ObservedGeneration: instance.Generation,
		})
		if err := r.Status().Update(ctx, instance); err != nil {
			log.Error(err, "Failed to update status")
		}
		return ctrl.Result{}, err
	}

	if !postgres.HasDrift(instance.Spec, current) {
		meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
			Type:               typeAvailablePostgresDatabase,
			Status:             metav1.ConditionTrue,
			Reason:             "Ready",
			Message:            "Database and user are in sync",
			ObservedGeneration: instance.Generation,
		})
		if err := r.Status().Update(ctx, instance); err != nil {
			log.Error(err, "Failed to update status")
		}

		log.V(1).Info("Reconciliation completed, no drift detected")

		return ctrl.Result{RequeueAfter: 5 * time.Minute}, nil
	}

	meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
		Type:               typeProgressingPostgresDatabase,
		Status:             metav1.ConditionUnknown,
		Reason:             "Provisioning",
		Message:            "Reconciliation in progress",
		ObservedGeneration: instance.Generation,
	})
	if err := r.Status().Update(ctx, instance); err != nil {
		log.Error(err, "Failed to update status")
		return ctrl.Result{}, err
	}

	if !current.UserExists || !current.PasswordValid {
		err = postgres.CreateUser(ctx, adminConn, instance.Spec.DatabaseUsername, userPassword)
		if err != nil {
			meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
				Type:               typeDegradedPostgresDatabase,
				Status:             metav1.ConditionFalse,
				Reason:             "UserCreationFailed",
				Message:            err.Error(),
				ObservedGeneration: instance.Generation,
			})
			if err := r.Status().Update(ctx, instance); err != nil {
				log.Error(err, "Failed to update status")
			}
			return ctrl.Result{}, err
		}

		log.Info("User created", "user", instance.Spec.DatabaseUsername)
	}

	if !current.DatabaseExists {
		err = postgres.CreateDatabase(ctx, adminConn, instance.Spec.DatabaseName)
		if err != nil {
			meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
				Type:               typeDegradedPostgresDatabase,
				Status:             metav1.ConditionFalse,
				Reason:             "DatabaseCreationFailed",
				Message:            err.Error(),
				ObservedGeneration: instance.Generation,
			})
			if err := r.Status().Update(ctx, instance); err != nil {
				log.Error(err, "Failed to update status")
			}
			return ctrl.Result{}, err
		}

		log.Info("Database created", "database", instance.Spec.DatabaseName)
	}

	if !current.PermissionsGranted {
		dbConn, err := postgres.Connection(*postgresRef.Host, *postgresRef.Port, *postgresRef.AdminUsername, adminPassword, instance.Spec.DatabaseName)
		if err != nil {
			meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
				Type:               typeDegradedPostgresDatabase,
				Status:             metav1.ConditionFalse,
				Reason:             "DatabaseConnectionFailed",
				Message:            err.Error(),
				ObservedGeneration: instance.Generation,
			})
			if err := r.Status().Update(ctx, instance); err != nil {
				log.Error(err, "Failed to update status")
			}
			return ctrl.Result{}, err
		}
		defer dbConn.Close(ctx)

		err = postgres.GrantPermissions(ctx, dbConn, instance.Spec.DatabaseUsername)
		if err != nil {
			meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
				Type:               typeDegradedPostgresDatabase,
				Status:             metav1.ConditionFalse,
				Reason:             "GrantPermissionsFailed",
				Message:            err.Error(),
				ObservedGeneration: instance.Generation,
			})
			if err := r.Status().Update(ctx, instance); err != nil {
				log.Error(err, "Failed to update status")
			}
			return ctrl.Result{}, err
		}

		log.Info("Permissions granted", "user", instance.Spec.DatabaseUsername)
	}

	meta.SetStatusCondition(&instance.Status.Conditions, metav1.Condition{
		Type:               typeAvailablePostgresDatabase,
		Status:             metav1.ConditionTrue,
		Reason:             "Ready",
		Message:            "Database and user successfully provisioned",
		ObservedGeneration: instance.Generation,
	})
	if err := r.Status().Update(ctx, instance); err != nil {
		log.Error(err, "Failed to update status")
		return ctrl.Result{}, err
	}

	log.V(1).Info("Reconciliation completed")

	return ctrl.Result{RequeueAfter: 5 * time.Minute}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *PostgresDatabaseReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&dbv1alpha1.PostgresDatabase{}).
		Named("postgresdatabase").
		Complete(r)
}

func (r *PostgresDatabaseReconciler) resolvePostgresRef(instance *dbv1alpha1.PostgresDatabase) dbv1alpha1.PostgresRef {
	resolved := dbv1alpha1.PostgresRef{}

	// Start from the default
	if r.DefaultPostgresRef != nil {
		resolved = *r.DefaultPostgresRef
	}

	// Override with the values of the CR if defined
	ref := instance.Spec.PostgresRef
	if ref.Host != nil {
		resolved.Host = ref.Host
	}
	if ref.Port != nil {
		resolved.Port = ref.Port
	}
	if ref.AdminDatabase != nil {
		resolved.AdminDatabase = ref.AdminDatabase
	}
	if ref.AdminUsername != nil {
		resolved.AdminUsername = ref.AdminUsername
	}
	if ref.AdminSecretName != nil {
		resolved.AdminSecretName = ref.AdminSecretName
	}
	if ref.AdminSecretKey != nil {
		resolved.AdminSecretKey = ref.AdminSecretKey
	}
	if ref.AdminSecretNamespace != nil {
		resolved.AdminSecretNamespace = ref.AdminSecretNamespace
	}

	return resolved
}
