package core

import "gorm.io/gorm"

// DBOf exposes a Service's database handle to the tests of package
// core_test, which cannot be internal: they use coretest, which imports
// core.
func DBOf(s *Service) *gorm.DB { return s.db }
