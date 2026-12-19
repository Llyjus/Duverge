package com.duverge.userdata.repository;

import java.util.List;
import java.util.Optional;

import org.springframework.data.domain.Pageable;

import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Lock;
import org.springframework.data.jpa.repository.Query;

import jakarta.persistence.LockModeType;

import com.duverge.userdata.entity.MatchResult;

public interface MatchResultRepository extends JpaRepository<MatchResult, Long> {
    List<MatchResult> findByCompletionIdOrInstanceId(String completionId, String instanceId);

    @Lock(LockModeType.PESSIMISTIC_WRITE)
    @Query("select m from MatchResult m where m.id = ?1")
    Optional<MatchResult> lockById(Long id);

    @Query("""
            select m.id from MatchResult m where m.id > ?1 and not exists
            (select e.id from ProgressEntry e where e.completionId = m.completionId)
            order by m.id
            """)
    List<Long> pendingAfter(long cursor, Pageable page);
}
